package core

import (
	"fmt"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type outgoingRewrite struct {
	inTable    bool
	rawLink    string
	wikiSyntax string
	newRawLink string
	linkType   linkmodel.LinkType
	lineStart  int
	targetPath vaultpath.Path
}

type movedFileRewrite struct {
	move             moveInfo
	original         []byte
	content          []byte
	info             os.FileInfo
	outRewrites      []outgoingRewrite
	markdownOverlaps []markdownOverlap
	rewriteTarget    os.FileInfo
}

type dirMoveMaps struct {
	rm           *resolveMaps
	beforePaths  *resolveMaps
	movedFromTo  map[string]string
	movedNodeIDs map[int64]bool
}

func adjustMapsForDirMove(db indexdb.Querier, vault disk.Path, moves []moveInfo) (*dirMoveMaps, error) {
	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}
	beforePaths := rm.snapshotPathLookups()

	movedFromTo := make(map[string]string, len(moves))
	movedNodeIDs := make(map[int64]bool, len(moves))
	for _, m := range moves {
		if m.isAsset {
			rm.removeAsset(m.from)
		} else {
			rm.removeNote(m.from)
		}
	}
	var destinationChanged bool
	for i := range moves {
		m := &moves[i]
		if rm.mode.UsesNearestBasename() {
			relative, err := disk.Rel(vault, m.toDisk)
			if err != nil {
				return nil, err
			}
			to := vaultpath.Normalize(relative)
			destinationChanged = destinationChanged || to != m.to
			m.to = to
			rm.setPathSpelling(to, relative)
		}
		movedFromTo[m.from.String()] = m.to.String()
		movedNodeIDs[m.nodeID] = true
		if m.isAsset {
			rm.registerAsset(m.to, m.nodeID)
			rm.addAsset(m.to)
		} else {
			rm.registerNote(m.to, m.nodeID)
			rm.addNote(m.to)
		}
	}
	if destinationChanged {
		if err := checkDuplicateMoveDestinations(moves); err != nil {
			return nil, err
		}
		if err := checkDestinationsFree(db, moves); err != nil {
			return nil, err
		}
	}
	return &dirMoveMaps{
		rm:           rm,
		beforePaths:  beforePaths,
		movedFromTo:  movedFromTo,
		movedNodeIDs: movedNodeIDs,
	}, nil
}

// collectIncomingRewritesForDir scans edges that target any moved node from external
// sources and decides which need rewriting based on basename/path resolution.
func collectIncomingRewritesForDir(db indexdb.Querier, moves []moveInfo, dm *dirMoveMaps) ([]rewriteEntry, error) {
	nodeIDs := make([]int64, 0, len(moves))
	nodeIDToPath := make(map[int64]string, len(moves))
	for _, m := range moves {
		nodeIDs = append(nodeIDs, m.nodeID)
		nodeIDToPath[m.nodeID] = m.to.String()
	}

	var incomingRewrites []rewriteEntry
	const batchSize = 500
	for batchStart := 0; batchStart < len(nodeIDs); batchStart += batchSize {
		batchEnd := batchStart + batchSize
		if batchEnd > len(nodeIDs) {
			batchEnd = len(nodeIDs)
		}
		batch := nodeIDs[batchStart:batchEnd]

		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rewriteLinkTypeSQL, rewriteLinkTypeArgs := indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
		query := fmt.Sprintf(
			`SELECT e.id, e.raw_link, e.wiki_syntax, e.link_type, e.line_start, sn.path, sn.id, e.in_table, e.target_id
			 FROM edges e JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
			 WHERE %s AND %s`,
			indexdb.In("e.target_id", indexdb.Placeholders(len(batch))),
			rewriteLinkTypeSQL,
		)
		rows, err := db.Query(query, append(args, rewriteLinkTypeArgs...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var re rewriteEntry
			var targetID int64
			if err := rows.Scan(&re.edgeID, &re.rawLink, &re.wikiSyntax, &re.linkType, &re.lineStart, &re.sourcePath, &re.sourceID, &re.inTable, &targetID); err != nil {
				rows.Close()
				return nil, err
			}
			if dm.movedNodeIDs[re.sourceID] {
				continue
			}
			toPath := nodeIDToPath[targetID]
			if toPath == "" {
				continue
			}

			if dm.rm.mode.UsesNearestBasename() {
				if isBasenameRawLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable) {
					continue
				}
				re.newRawLink, err = shortestMovedPathLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable, re.sourcePath, vaultpath.Normalize(toPath), dm.rm, true)
				if err != nil {
					rows.Close()
					return nil, err
				}
				if re.newRawLink == re.rawLink {
					continue
				}
			} else {
				if dm.rm.resolvesIndexedBasename(re.sourcePath, vaultpath.Normalize(toPath), re.rawLink, re.wikiSyntax, re.linkType, re.inTable) {
					continue
				}
				re.newRawLink = rewriteMovedVaultLink(re.rawLink, re.wikiSyntax, re.linkType, toPath, dm.rm.mode, dm.rm, re.inTable)
			}
			incomingRewrites = append(incomingRewrites, re)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return incomingRewrites, nil
}

func collectCollateralRewritesForDir(db indexdb.Querier, moves []moveInfo, dm *dirMoveMaps) ([]rewriteEntry, error) {
	if dm.rm.mode.UsesNearestBasename() {
		return nil, nil
	}
	before, after := dm.beforePaths.paths(), dm.rm.paths()
	notes, err := collectCollateralRewritesForSpace(db, moves, dm.movedNodeIDs, linkmodel.NodeTypeNote, before.Notes, after.Notes, vaultpath.NoteBasename)
	if err != nil {
		return nil, err
	}
	assets, err := collectCollateralRewritesForSpace(db, moves, dm.movedNodeIDs, linkmodel.NodeTypeAsset, before.Assets, after.Assets, vaultpath.AssetBasename)
	if err != nil {
		return nil, err
	}
	return append(notes, assets...), nil
}

func collectCollateralRewritesForSpace[K comparable](db indexdb.Querier, moves []moveInfo, movedNodeIDs map[int64]bool, kind linkmodel.NodeType,
	before, after func(K) resolution.BasenameMatches, key func(vaultpath.Path) K) ([]rewriteEntry, error) {
	affected := make(map[K]bool)
	assets := kind == linkmodel.NodeTypeAsset
	for _, m := range moves {
		if m.isAsset != assets {
			continue
		}
		basename := key(m.to)
		current := after(basename)
		if current.Count > 1 && (before(basename).Root == (vaultpath.Path{}) || current.Root == (vaultpath.Path{})) {
			affected[basename] = true
		}
	}
	return queryCollateralRewrites(db, kind, affected, movedNodeIDs, key)
}

func collectMarkdownPathRewrites(db indexdb.Querier, dm *dirMoveMaps) ([]rewriteEntry, error) {
	edges, err := indexedMarkdownPathEdges(db, dm.rm.mode)
	if err != nil {
		return nil, err
	}
	var rewrites []rewriteEntry
	for _, edge := range edges {
		if !edge.linkType.IsInlineMarkdown() || edge.targetType != linkmodel.NodeTypeNote ||
			dm.movedNodeIDs[edge.sourceID] || dm.movedNodeIDs[edge.targetID] {
			continue
		}
		if dm.markdownPathTakingMovedNote(edge.sourcePath, edge.sourcePath, edge.link, edge.link) == (vaultpath.Path{}) {
			continue
		}
		rewrite := edge.rewriteEntry
		raw, err := shortestMovedPathLink(edge.rawLink, edge.wikiSyntax, edge.linkType, edge.inTable, edge.sourcePath, edge.target, dm.rm, dm.rm.mode.UsesNearestBasename())
		if err != nil {
			return nil, err
		}
		rewrite.newRawLink = raw
		rewrites = append(rewrites, rewrite)
	}
	return rewrites, nil
}

func (dm *dirMoveMaps) markdownPathTakingMovedNote(beforeSource, afterSource vaultpath.Path, original, candidate linkOccur) vaultpath.Path {
	after := dm.rm.markdownPathTarget(afterSource, candidate)
	if dm.movedNodeIDs[dm.rm.pathToID[after]] && dm.beforePaths.markdownPathTarget(beforeSource, original) != after {
		return after
	}
	return vaultpath.Path{}
}

func (dm *dirMoveMaps) protectMovedMarkdownPath(beforeSource, afterSource, expected vaultpath.Path, original linkOccur, planned string) (string, error) {
	candidate := original
	if planned != "" {
		tail, ok := linkparse.MarkdownRawLinkTail(planned, dm.rm.mode)
		if !ok {
			return "", nil
		}
		candidate, ok = linkparse.MarkdownOccurrence(planned[tail.Start:tail.End], planned, linkmodel.Markdown, original.LineStart())
		if !ok {
			return "", nil
		}
	}
	if dm.rm.markdownPathTarget(afterSource, candidate) == expected {
		return "", nil
	}
	before := dm.beforePaths.markdownPathTarget(beforeSource, original)
	_, targetMoved := dm.movedFromTo[before.String()]
	if !targetMoved && dm.markdownPathTakingMovedNote(beforeSource, afterSource, original, candidate) == (vaultpath.Path{}) {
		return "", nil
	}
	return shortestMovedPathLink(original.RawLink(), original.WikiSyntax(), original.LinkType(), original.InTable(), afterSource, expected, dm.rm, dm.rm.mode.UsesNearestBasename())
}

// buildMovedFileRewrites reads each moved note from disk and computes its outgoing
// link rewrites. Assets have no outgoing links and are omitted.
func buildMovedFileRewrites(db indexdb.Querier, linkKeys []string, moves []moveInfo, dm *dirMoveMaps, needDiskMove bool) ([]movedFileRewrite, error) {
	linkMaps := movedLinkMaps{
		movedFromTo: dm.movedFromTo,
		resolve:     dm.rm,
	}
	var movedFileRewrites []movedFileRewrite
	for _, m := range moves {
		if m.isAsset {
			continue
		}
		var diskPath disk.Path
		if needDiskMove {
			diskPath = m.fromDisk
		} else {
			diskPath = m.toDisk
		}
		content, info, err := mutation.ReadRewriteFile(diskPath)
		if err != nil {
			return nil, err
		}
		mfr := movedFileRewrite{
			move:     m,
			original: content,
			content:  content,
			info:     info,
		}

		source := string(content)
		links := linkparse.Parse(source, linkKeys, dm.rm.mode).Links
		var targets map[movedEdgeKey]string
		var lines []string
		plannedDefinitions := make(map[int]bool)
		for _, link := range links {
			if !link.LinkType().PathChecked() {
				continue
			}
			outside := linkDestinationError(m.from, link) != nil
			switch {
			case link.LinkType().IsRawPath():
				if outside {
					if err := validateMovedOutsideRawPath(m, link); err != nil {
						return nil, err
					}
				}
				continue
			case link.LinkType().HasReferenceDefinition():
				line := link.ReferenceDefinitionLine()
				if outside && link.IsRelative() && !plannedDefinitions[line] {
					if lines == nil {
						lines = strings.Split(source, "\n")
					}
					rewrite, ok, err := rewriteMovedOutsideReference(lines[line-1], line, m)
					if err != nil {
						return nil, err
					}
					if ok {
						mfr.outRewrites = append(mfr.outRewrites, rewrite)
					}
					plannedDefinitions[line] = true
				}
				continue
			}

			var preMoveTargetPath string
			if !outside && (link.IsBasename() || link.Target() != "") {
				if targets == nil {
					targets, err = loadMovedEdgeTargets(db, m.nodeID)
					if err != nil {
						return nil, err
					}
				}
				preMoveTargetPath = targets[movedEdgeKey{link.RawLink(), link.LineStart(), link.InTable(), link.WikiSyntax()}]
			}
			rewrite, ok, err := rewriteMovedOutgoingLink(link, m.from.String(), m.to.String(), preMoveTargetPath, linkMaps, dm.rm.mode)
			if err != nil {
				return nil, err
			}
			if link.LinkType().IsInlineMarkdown() && preMoveTargetPath != "" {
				target := preMoveTargetPath
				if moved, exists := dm.movedFromTo[target]; exists {
					target = moved
				}
				expected := vaultpath.Normalize(target)
				if _, isNote := dm.rm.pathToID[expected]; isNote {
					protected, err := dm.protectMovedMarkdownPath(m.from, m.to, expected, link, rewrite.newRawLink)
					if err != nil {
						return nil, err
					}
					if protected != "" {
						rewrite, ok = newOutgoingRewrite(link, protected), true
						rewrite.targetPath = expected
					}
				}
			}
			if ok {
				mfr.outRewrites = append(mfr.outRewrites, rewrite)
			}
		}
		movedFileRewrites = append(movedFileRewrites, mfr)
	}
	return movedFileRewrites, nil
}

type movedEdgeKey struct {
	rawLink    string
	lineStart  int
	inTable    bool
	wikiSyntax string
}

// loadMovedEdgeTargets reads the pre-move targets of one note's rewritable
// edges in a single query. Phantom targets map to "". Edges sharing a key
// resolve to the same target, so any of them gives the same path.
func loadMovedEdgeTargets(db indexdb.Querier, sourceID int64) (map[movedEdgeKey]string, error) {
	typeSQL, typeArgs := indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
	rows, err := db.Query(fmt.Sprintf(`SELECT e.raw_link, e.line_start, e.in_table, e.wiki_syntax, COALESCE(tn.path, '')
		FROM edges e JOIN nodes tn ON tn.id = e.target_id
		WHERE e.source_id = ? AND %s`, typeSQL), append([]any{sourceID}, typeArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := make(map[movedEdgeKey]string)
	for rows.Next() {
		var rawLink, wikiSyntax, path string
		var line indexdb.NullInt64
		var inTable int
		if err := rows.Scan(&rawLink, &line, &inTable, &wikiSyntax, &path); err != nil {
			return nil, err
		}
		if !line.Valid || (inTable != 0 && inTable != 1) {
			continue
		}
		targets[movedEdgeKey{rawLink, int(line.Int64), inTable == 1, wikiSyntax}] = path
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return targets, nil
}

// queryCollateralRewrites finds basename links to non-moved nodes in the given space
// matching the normalized basename keys that need rewriting after a collision or
// root-priority change.
// The JOIN condition tn.exists_flag = 1 excludes phantom nodes (path=NULL), which
// have no disk content to rewrite.
func queryCollateralRewrites[K comparable](db indexdb.Querier, nodeType linkmodel.NodeType, keys map[K]bool, movedNodeIDs map[int64]bool, key func(vaultpath.Path) K) ([]rewriteEntry, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rewriteLinkTypeSQL, rewriteLinkTypeArgs := indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
	rows, err := db.Query(fmt.Sprintf(
		`SELECT e.id, e.raw_link, e.wiki_syntax, e.link_type, e.line_start, sn.path, sn.id, e.in_table, tn.path, tn.id
		 FROM edges e
		 JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		 JOIN nodes tn ON tn.id = e.target_id AND tn.type = ? AND tn.exists_flag = 1
		 WHERE %s`, rewriteLinkTypeSQL),
		append([]any{nodeType}, rewriteLinkTypeArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []rewriteEntry
	for rows.Next() {
		var re rewriteEntry
		var targetPath string
		var targetNodeID int64
		if err := rows.Scan(&re.edgeID, &re.rawLink, &re.wikiSyntax, &re.linkType, &re.lineStart, &re.sourcePath, &re.sourceID, &re.inTable, &targetPath, &targetNodeID); err != nil {
			return nil, err
		}
		// Match with the same Unicode/NFC key used to detect the collision.
		// SQLite's built-in case-insensitive comparison only covers ASCII.
		if !keys[key(vaultpath.Normalize(targetPath))] {
			continue
		}
		if movedNodeIDs[re.sourceID] {
			continue
		}
		if !isBasenameRawLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable) {
			continue
		}
		if movedNodeIDs[targetNodeID] {
			continue // incoming to moved file, handled in Phase 2
		}
		re.newRawLink = rewriteRawLink(re.rawLink, re.wikiSyntax, re.linkType, targetPath, linkmodel.WikilinkStrict, nil, re.inTable)
		result = append(result, re)
	}
	return result, rows.Err()
}
