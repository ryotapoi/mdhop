package core

import (
	"errors"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func prepareMovedFileRewrites(vaultPath string, movedFileRewrites []movedFileRewrite, needDiskMove bool, mode linkmodel.WikilinkMode) error {
	for i, mfr := range movedFileRewrites {
		if len(mfr.outRewrites) == 0 {
			continue
		}
		sourcePath, fullPath := mfr.move.to, mfr.move.toDisk
		if needDiskMove {
			sourcePath, fullPath = mfr.move.from, mfr.move.fromDisk
		}
		if err := mutation.ValidateVaultWritePath(disk.FromOS(vaultPath), fullPath); err != nil {
			return err
		}
		for j := range mfr.outRewrites {
			mfr.outRewrites[j].sourcePath = sourcePath
		}
		candidate, err := rewriteContentCandidate(mfr.content, mfr.outRewrites, mode)
		if err != nil {
			return err
		}
		movedFileRewrites[i].content = candidate.content
		movedFileRewrites[i].markdownOverlaps = candidate.markdownOverlaps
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

func reindexNote(db indexdb.Writer, id int64, path vaultpath.Path, parsed parseResult, cfg MetaConfig, rm *resolveMaps) ([]string, error) {
	if _, err := db.Exec("DELETE FROM edges WHERE source_id = ?", id); err != nil {
		return nil, err
	}
	if err := deleteMetaByNode(db, id); err != nil {
		return nil, err
	}
	if err := indexParsedLinks(db, id, path, parsed.Links, rm); err != nil {
		return nil, err
	}
	return insertMetaEntries(db, id, path.String(), parsed.Meta, cfg)
}

func updateExternalRewriteIndex(tx indexdb.Writer, metaCfg MetaConfig, rm *resolveMaps, files []preparedFileRewrite, signatures map[int64]fileSignature) error {
	for _, file := range files {
		sourceID := file.entries[0].sourceID
		if _, err := reindexNote(tx, sourceID, file.path, file.parsed, metaCfg, rm); err != nil {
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
		id         int64
		sourcePath vaultpath.Path
		indexedLinkText
	}
	var edges []phantomEdge
	for rows.Next() {
		var e phantomEdge
		if err := rows.Scan(&e.id, &e.raw, &e.syntax, &e.kind, &e.sourcePath, &e.reference, &e.inTable); err != nil {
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
		link, ok := e.occurrence(rm.mode)
		if !ok {
			continue
		}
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
