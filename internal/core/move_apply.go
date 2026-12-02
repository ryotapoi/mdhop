package core

import (
	"database/sql"
	"errors"
)

// prepareMovedFileRewrites validates every moved-note candidate before disk
// writes begin. The candidate remains attached for both writing and DB reparse.
func prepareMovedFileRewrites(vaultPath string, movedFileRewrites []movedFileRewrite, needDiskMove bool) error {
	for i, mfr := range movedFileRewrites {
		if len(mfr.outRewrites) == 0 {
			continue
		}
		sourcePath, fullPath := mfr.move.to, mfr.move.toDisk
		if needDiskMove {
			sourcePath, fullPath = mfr.move.from, mfr.move.fromDisk
		}
		if err := validateVaultWritePath(vaultPath, fullPath); err != nil {
			return err
		}
		rewrites := make([]rewriteEntry, 0, len(mfr.outRewrites))
		for _, ow := range mfr.outRewrites {
			rewrites = append(rewrites, rewriteEntry{
				inTable: ow.inTable, rawLink: ow.rawLink, wikiSyntax: ow.wikiSyntax, newRawLink: ow.newRawLink,
				linkType: ow.linkType, lineStart: ow.lineStart, sourcePath: sourcePath,
			})
		}
		candidate, err := rewriteContentCandidate(mfr.content, rewrites)
		if err != nil {
			return err
		}
		movedFileRewrites[i].content = candidate.content
		movedFileRewrites[i].markdownOverlaps = candidate.markdownOverlaps
		for j, re := range rewrites {
			movedFileRewrites[i].outRewrites[j].newRawLink = re.newRawLink
		}
	}
	return nil
}

func applyMovedFileRewrites(vaultPath string, movedFileRewrites []movedFileRewrite, needDiskMove bool, backups []rewriteBackup) ([]rewriteBackup, error) {
	for _, mfr := range movedFileRewrites {
		if len(mfr.outRewrites) == 0 {
			continue
		}
		fullPath := mfr.move.toDisk
		if needDiskMove {
			fullPath = mfr.move.fromDisk
		}
		if err := validateVaultWritePath(vaultPath, fullPath); err != nil {
			return backups, err
		}
	}
	for _, mfr := range movedFileRewrites {
		if len(mfr.outRewrites) == 0 {
			continue
		}
		m := mfr.move
		diskPath, fullPath := m.to, m.toDisk
		if needDiskMove {
			diskPath, fullPath = m.from, m.fromDisk
		}
		current, info, err := checkRewriteContent(fullPath, mfr.original, mfr.info, backups)
		if err != nil {
			return backups, err
		}
		backup := rewriteBackup{path: diskPath, fullPath: fullPath, content: current, perm: mfr.info.Mode().Perm(), mtime: mfr.info.ModTime(), writtenInfo: info, writtenContent: mfr.content}
		backups = append(backups, backup)
		if err := writeFilePreservePerm(fullPath, mfr.content, backup.perm); err != nil {
			return backups, err
		}
	}
	return backups, nil
}

func indexExternalRewrites(tx dbExecer, metaCfg MetaConfig, rm *resolveMaps, files []preparedFileRewrite, rewrites []rewriteEntry, signatures map[int64]fileSignature) ([]RewrittenLink, error) {
	for _, file := range files {
		sourceID := file.entries[0].sourceID
		parsed := file.parsed
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", sourceID); err != nil {
			return nil, err
		}
		if err := indexParsedLinks(tx, sourceID, file.path, parsed.Links, rm); err != nil {
			return nil, err
		}
		if err := deleteMetaByNode(tx, sourceID); err != nil {
			return nil, err
		}
		if _, err := insertMetaEntries(tx, sourceID, file.path, parsed.Meta, metaCfg); err != nil {
			return nil, err
		}
		signature := signatures[sourceID]
		if _, err := rewriteTxExec(tx, "UPDATE nodes SET mtime_ns = ?, size = ? WHERE id = ? AND type = 'note'", signature.mtimeNS, signature.size, sourceID); err != nil {
			return nil, err
		}
	}

	var result []RewrittenLink
	for _, re := range rewrites {
		result = append(result, RewrittenLink{
			File:    re.sourcePath,
			OldLink: re.rawLink,
			NewLink: re.newRawLink,
		})
	}
	return result, nil
}

// promotePhantom reassigns only edges that resolve to the real node in the
// post-operation maps. Unresolved edges retain the shared phantom. The bool
// reports whether at least one edge was promoted, including partial promotion.
func promotePhantom(tx dbExecer, phantomName string, realNodeID int64, realPath string, rm *resolveMaps) (bool, error) {
	var phantomID int64
	err := tx.QueryRow("SELECT id FROM nodes WHERE node_key = ?", phantomKey(phantomName)).Scan(&phantomID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	rows, err := tx.Query(`SELECT e.id, e.raw_link, e.wiki_syntax, e.link_type, sn.path, COALESCE(e.reference_target,''), e.in_table
		FROM edges e JOIN nodes sn ON sn.id = e.source_id
		WHERE e.target_id = ?`, phantomID)
	if err != nil {
		return false, err
	}
	type phantomEdge struct {
		id              int64
		rawLink         string
		wikiSyntax      string
		linkType        LinkType
		sourcePath      string
		referenceTarget string
		inTable         bool
	}
	var edges []phantomEdge
	for rows.Next() {
		var e phantomEdge
		if err := rows.Scan(&e.id, &e.rawLink, &e.wikiSyntax, &e.linkType, &e.sourcePath, &e.referenceTarget, &e.inTable); err != nil {
			rows.Close()
			return false, err
		}
		edges = append(edges, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}

	promoted := 0
	for _, e := range edges {
		var links []linkOccur
		switch e.linkType {
		case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
			links = parseWikiLinks(e.rawLink, e.wikiSyntax, 0, e.inTable)
		case LinkTypeMarkdown:
			links = parseMarkdownLinks(e.rawLink, 0)
		case LinkTypeMarkdownReference:
			if occ, ok := markdownDestinationOccur(e.referenceTarget, e.rawLink, e.linkType, 0); ok {
				links = []linkOccur{occ}
			}
		case LinkTypeFrontmatterPath:
			if occ, ok := frontmatterPathOccur(e.rawLink, 0); ok {
				links = []linkOccur{occ}
			}
		}
		if len(links) != 1 {
			continue
		}
		link := links[0]
		link.linkType = e.linkType
		resolved, _, err := resolveLinkWithBackend(e.sourcePath, link, dryLinkResolver{rm: rm})
		if err != nil || resolved != realPath {
			continue
		}
		if _, err := tx.Exec("UPDATE edges SET target_id = ? WHERE id = ?", realNodeID, e.id); err != nil {
			return false, err
		}
		promoted++
	}
	if promoted == len(edges) {
		if _, err := tx.Exec("DELETE FROM nodes WHERE id = ?", phantomID); err != nil {
			return false, err
		}
	}
	return promoted > 0, nil
}
