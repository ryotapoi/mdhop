package core

// RuleResolvedLink is an indexed basename link resolved among multiple candidates.
type RuleResolvedLink struct {
	SourcePath string
	Line       int
	RawLink    string
	Name       string
	Target     string
	Candidates []string
	Rule       string
}

func ruleResolvedLinks(db dbExecer, opts DiagnoseOptions) ([]RuleResolvedLink, error) {
	mode, err := wikilinkModeFromIndex(db)
	if err != nil {
		return nil, err
	}

	candidates := make(map[NodeType]map[string][]string)
	for _, nodeType := range []NodeType{NodeTypeNote, NodeTypeAsset} {
		conflicts, err := basenameConflicts(db, nodeType, nil)
		if err != nil {
			return nil, err
		}
		candidates[nodeType] = make(map[string][]string, len(conflicts))
		for _, group := range conflicts {
			candidates[nodeType][matchKey(group.Name)] = group.Paths
		}
	}

	filterSQL, filterArgs := opts.sourceNoteFilterSQL()
	args := []any{LinkTypeWikilink, LinkTypeFrontmatterWikilink, LinkTypeFrontmatterPath, NodeTypeNote, NodeTypeAsset}
	rows, err := db.Query(`SELECT src.path, e.line_start, e.raw_link, e.wiki_syntax, e.link_type, e.in_table, tgt.path, tgt.type
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE src.type='note' AND src.exists_flag=1
		  AND e.link_type IN (?, ?, ?)
		  AND tgt.type IN (?, ?) AND tgt.exists_flag=1`+filterSQL+`
		ORDER BY src.path, e.line_start, e.id`, append(args, filterArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []RuleResolvedLink
	for rows.Next() {
		var link RuleResolvedLink
		var syntax string
		var linkType LinkType
		var inTable bool
		var targetType NodeType
		if err := rows.Scan(&link.SourcePath, &link.Line, &link.RawLink, &syntax, &linkType, &inTable, &link.Target, &targetType); err != nil {
			return nil, err
		}
		switch mode {
		case WikilinkStrict:
			if !isRootFile(link.Target) {
				continue
			}
			link.Rule = "root"
		case WikilinkNearest:
			link.Rule = "nearest"
		}

		occ, ok := indexedRuleLinkOccurrence(link.RawLink, syntax, linkType, inTable)
		if !ok || !occ.isBasename || occ.target == "" {
			continue
		}
		nameKey := matchKey(occ.target)
		link.Candidates = candidates[targetType][nameKey]
		if len(link.Candidates) > 1 {
			link.Name = occ.target
			if targetType == NodeTypeNote && noteNameKey(link.Name) != nameKey {
				link.Name += ".md"
			}
			links = append(links, link)
		}
	}
	return links, rows.Err()
}

func indexedRuleLinkOccurrence(raw, syntax string, linkType LinkType, inTable bool) (linkOccur, bool) {
	if linkType == LinkTypeFrontmatterPath {
		return frontmatterPathOccur(raw, 0)
	}
	return wikilinkOccurrence(raw, syntax, 0, inTable)
}
