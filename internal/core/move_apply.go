package core

import (
	"errors"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

// prepareMovedFileRewrites validates every moved-note candidate before disk
// writes begin. The candidate remains attached for both writing and DB reparse.
func prepareMovedFileRewrites(vaultPath string, movedFileRewrites []movedFileRewrite, needDiskMove bool, mode linkmodel.WikilinkMode) error {
	for i, mfr := range movedFileRewrites {
		if len(mfr.outRewrites) == 0 {
			continue
		}
		sourcePath, fullPath := mfr.move.to, mfr.move.toDisk
		if needDiskMove {
			sourcePath, fullPath = mfr.move.from, mfr.move.fromDisk
		}
		if err := mutation.ValidateVaultWritePath(diskPathFromOS(vaultPath), fullPath); err != nil {
			return err
		}
		rewrites := make([]rewriteEntry, 0, len(mfr.outRewrites))
		for _, ow := range mfr.outRewrites {
			rewrites = append(rewrites, rewriteEntry{
				inTable: ow.inTable, rawLink: ow.rawLink, wikiSyntax: ow.wikiSyntax, newRawLink: ow.newRawLink,
				linkType: ow.linkType, lineStart: ow.lineStart, sourcePath: sourcePath,
			})
		}
		candidate, err := rewriteContentCandidate(mfr.content, rewrites, mode)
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

func plannedMovedFileRewrites(moved []movedFileRewrite, needDiskMove bool) []mutation.Rewrite {
	var rewrites []mutation.Rewrite
	for _, note := range moved {
		if len(note.outRewrites) == 0 {
			continue
		}
		move := note.move
		path, fullPath := move.to, move.toDisk
		if needDiskMove {
			path, fullPath = move.from, move.fromDisk
		}
		rewrites = append(rewrites, mutation.Rewrite{
			Path: path, FullPath: fullPath, SavedPath: move.to, SavedFullPath: move.toDisk,
			Original: note.original, Content: note.content, Info: note.info,
		})
	}
	return rewrites
}

func indexExternalRewrites(tx indexdb.Writer, metaCfg MetaConfig, rm *resolveMaps, files []preparedFileRewrite, rewrites []rewriteEntry, signatures map[int64]fileSignature) ([]RewrittenLink, error) {
	if err := updateExternalRewriteIndex(tx, metaCfg, rm, files, signatures); err != nil {
		return nil, err
	}
	return rewrittenLinksFromEntries(rewrites), nil
}

func updateExternalRewriteIndex(tx indexdb.Writer, metaCfg MetaConfig, rm *resolveMaps, files []preparedFileRewrite, signatures map[int64]fileSignature) error {
	for _, file := range files {
		sourceID := file.entries[0].sourceID
		parsed := file.parsed
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", sourceID); err != nil {
			return err
		}
		if err := indexParsedLinks(tx, sourceID, file.path, parsed.Links, rm); err != nil {
			return err
		}
		if err := deleteMetaByNode(tx, sourceID); err != nil {
			return err
		}
		if _, err := insertMetaEntries(tx, sourceID, file.path.String(), parsed.Meta, metaCfg); err != nil {
			return err
		}
		signature := signatures[sourceID]
		lines := countLines(string(file.candidate))
		if _, err := rewriteTxExec(tx, "UPDATE nodes SET mtime_ns = ?, size = ?, lines = ? WHERE id = ? AND type = "+indexdb.NoteType, signature.mtimeNS, signature.size, lines, sourceID); err != nil {
			return err
		}
	}

	return nil
}

func rewrittenLinksFromEntries(rewrites []rewriteEntry) []RewrittenLink {
	var result []RewrittenLink
	for _, re := range rewrites {
		result = append(result, RewrittenLink{
			File:    re.sourcePath.String(),
			OldLink: re.rawLink,
			NewLink: re.newRawLink,
		})
	}
	return result
}

// promotePhantom reassigns only edges that resolve to the real node in the
// post-operation maps. Unresolved edges retain the shared phantom. The bool
// reports whether at least one edge was promoted, including partial promotion.
func promotePhantom(tx indexdb.Writer, phantomName string, realNodeID int64, realPath string, rm *resolveMaps) (bool, error) {
	var phantomID int64
	err := tx.QueryRow("SELECT id FROM nodes WHERE node_key = ?", vaultpath.PhantomName(phantomName)).Scan(&phantomID)
	if errors.Is(err, indexdb.ErrNoRows) {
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
		linkType        linkmodel.LinkType
		sourcePath      vaultpath.Path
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
		switch {
		case e.linkType.IsWikilink():
			links = linkparse.ParseIndexedWikiLinks(e.rawLink, e.wikiSyntax, 0, e.inTable, e.linkType)
		case e.linkType.IsInlineMarkdown():
			links = linkparse.ParseIndexedMarkdownLinks(e.rawLink, 0, rm.mode, e.linkType)
		case e.linkType.HasReferenceDefinition():
			if occ, ok := linkparse.MarkdownOccurrence(e.referenceTarget, e.rawLink, e.linkType, 0); ok {
				links = []linkOccur{occ}
			}
		case e.linkType.IsRawPath():
			if occ, ok := linkparse.FrontmatterPath(e.rawLink, 0); ok {
				links = []linkOccur{occ}
			}
		}
		if len(links) != 1 {
			continue
		}
		link := links[0]
		resolved, _, err := resolveExistingLink(e.sourcePath, link, rm)
		if err != nil || resolved != vaultpath.Normalize(realPath) {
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
