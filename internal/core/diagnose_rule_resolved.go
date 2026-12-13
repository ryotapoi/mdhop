package core

import (
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type RuleResolvedLink struct {
	SourcePath string
	Line       int
	RawLink    string
	Name       string
	Target     string
	Candidates []string
	Rule       string
}

func ruleResolvedLinks(db indexdb.Querier, opts DiagnoseOptions) ([]RuleResolvedLink, error) {
	mode, err := indexdb.WikilinkMode(db)
	if err != nil {
		return nil, err
	}

	if !mode.RecognizesWikilinks() {
		return nil, nil
	}

	candidates := make(map[linkmodel.NodeType]map[string][]string)
	for _, nodeType := range []linkmodel.NodeType{linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset} {
		conflicts, err := basenameConflicts(db, nodeType, nil)
		if err != nil {
			return nil, err
		}
		candidates[nodeType] = make(map[string][]string, len(conflicts))
		for _, group := range conflicts {
			candidates[nodeType][vaultpath.MatchKey(group.Name)] = group.Paths
		}
	}

	filterSQL, filterArgs := opts.sourceNoteFilterSQL()
	typeSQL, typeArgs := indexdb.LinkTypeIn("e.link_type", wikiBasenameLinkTypes)
	args := append(typeArgs, linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset)
	rows, err := db.Query(`SELECT src.path, e.line_start, e.raw_link, e.wiki_syntax, e.link_type, e.in_table, tgt.path, tgt.type
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE src.type=`+indexdb.NoteType+` AND src.exists_flag=1
		  AND `+typeSQL+`
		  AND `+indexdb.In("tgt.type", "?, ?")+` AND tgt.exists_flag=1`+filterSQL+`
		ORDER BY src.path, e.line_start, e.id`, append(args, filterArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []RuleResolvedLink
	var maps *resolveMaps
	for rows.Next() {
		var link RuleResolvedLink
		var syntax string
		var linkType linkmodel.LinkType
		var inTable bool
		var targetType linkmodel.NodeType
		if err := rows.Scan(&link.SourcePath, &link.Line, &link.RawLink, &syntax, &linkType, &inTable, &link.Target, &targetType); err != nil {
			return nil, err
		}
		name, ok := indexedBasenameLinkName(link.RawLink, syntax, linkType, inTable)
		if !ok || name == "" {
			continue
		}
		nameKey := vaultpath.MatchKey(name)
		link.Candidates = candidates[targetType][nameKey]
		if len(link.Candidates) <= 1 {
			continue
		}
		if maps == nil {
			maps, err = buildMapsFromDB(db)
			if err != nil {
				return nil, err
			}
		}
		selected, err := maps.paths().LookupBasename(vaultpath.Normalize(link.SourcePath), name)
		if err != nil || selected.Rule == "" || selected.Path != vaultpath.Normalize(link.Target) {
			continue
		}
		link.Rule = string(selected.Rule)
		link.Name = name
		if targetType == linkmodel.NodeTypeNote && vaultpath.ParseNoteName(link.Name).String() != nameKey {
			link.Name += ".md"
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

func indexedBasenameLinkName(raw, syntax string, linkType linkmodel.LinkType, inTable bool) (string, bool) {
	var occ linkOccur
	var ok bool
	if linkType.IsRawPath() {
		occ, ok = linkparse.FrontmatterPath(raw, 0)
	} else {
		occ, ok = linkparse.WikiOccurrence(raw, syntax, 0, inTable)
	}
	self := occ.Target() == "" && occ.Subpath() != ""
	return occ.Target(), ok && occ.IsBasename() && !self
}
