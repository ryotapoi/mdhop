package core

func validateMovePhantomWikilinks(db dbExecer, moves []moveInfo, rm *resolveMaps) error {
	ambiguousPhantoms := make(map[string]bool)
	for _, move := range moves {
		for _, path := range []string{move.from.normalized, move.to.normalized} {
			name := nodeNameFor(path, move.isAsset)
			if isAmbiguousBasenameLink(name, rm) {
				ambiguousPhantoms[phantomKey(name)] = true
			}
		}
	}
	if len(ambiguousPhantoms) == 0 {
		return nil
	}

	rows, err := db.Query(`SELECT tn.node_key, sn.path, e.raw_link, e.wiki_syntax, e.in_table
		FROM edges e
		JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		JOIN nodes tn ON tn.id = e.target_id AND tn.type = ?
		WHERE e.link_type IN (?, ?)
		ORDER BY e.id`, NodeTypePhantom, LinkTypeWikilink, LinkTypeFrontmatterWikilink)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key, source, raw, syntax string
		var inTable bool
		if err := rows.Scan(&key, &source, &raw, &syntax, &inTable); err != nil {
			return err
		}
		if !ambiguousPhantoms[key] {
			continue
		}
		link, ok := wikilinkOccurrence(raw, syntax, 0, inTable)
		if ok && link.isBasename {
			if err := validateParsedLink(source, link, rm); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}
