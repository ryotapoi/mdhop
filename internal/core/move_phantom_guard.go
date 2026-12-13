package core

import (
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func validateMovePhantomWikilinks(db indexdb.Querier, moves []moveInfo, rm *resolveMaps) error {
	ambiguousPhantoms := make(map[string]bool)
	for _, move := range moves {
		for _, path := range []string{move.from.String(), move.to.String()} {
			name := nodeNameFor(path, move.isAsset)
			if isAmbiguousBasenameLink(name, rm) {
				ambiguousPhantoms[vaultpath.PhantomName(name).String()] = true
			}
		}
	}
	if len(ambiguousPhantoms) == 0 {
		return nil
	}

	typeSQL, args := indexdb.LinkTypeIn("e.link_type", wikiLinkTypes)
	rows, err := db.Query(`SELECT tn.node_key, sn.path, e.raw_link, e.wiki_syntax, e.in_table
		FROM edges e
		JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		JOIN nodes tn ON tn.id = e.target_id AND tn.type = ?
		WHERE `+typeSQL+`
		ORDER BY e.id`, append([]any{linkmodel.NodeTypePhantom}, args...)...)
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
		link, ok := linkparse.WikiOccurrence(raw, syntax, 0, inTable)
		if ok && link.IsBasename() {
			if err := validateParsedLink(source, link, rm); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}
