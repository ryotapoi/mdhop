package core

import (
	"database/sql"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// outgoingRewrite records a single outgoing link rewrite in the moved file.
type outgoingRewrite struct {
	inTable    bool
	rawLink    string
	wikiSyntax string
	newRawLink string
	linkType   LinkType
	lineStart  int
	targetPath logicalPath
}

// movedFileRewrite keeps one moved note together with its candidate content and rewrites.
type movedFileRewrite struct {
	move             moveInfo
	original         []byte
	content          []byte
	info             os.FileInfo
	outRewrites      []outgoingRewrite
	markdownOverlaps []markdownOverlap
	rewriteTarget    os.FileInfo
}

// dirMoveMaps captures the resolveMaps state before and after applying directory move
// path adjustments, used for root-priority decisions during link rewrite.
type dirMoveMaps struct {
	rm                *resolveMaps
	beforePaths       *resolveMaps
	preMoveNoteRoots  map[string]logicalPath
	preMoveAssetRoots map[string]logicalPath
	movedFromTo       map[string]string
	movedNodeIDs      map[int64]bool
}

// adjustMapsForDirMove builds resolveMaps then snapshots the pre-move root candidates and
// applies the move (remove from-paths, add to-paths, rebuild basename maps).
func adjustMapsForDirMove(db dbExecer, vault disk.Path, moves []moveInfo) (*dirMoveMaps, error) {
	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}
	beforePaths := rm.snapshotPathLookups()

	preMoveNoteRoots := maps.Clone(rm.rootBasenameToPath)
	preMoveAssetRoots := maps.Clone(rm.assetRootBasenameToPath)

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
		if rm.nearest != nil {
			relative, err := disk.Rel(vault, m.toDisk)
			if err != nil {
				return nil, err
			}
			to := logicalPathOf(relative)
			destinationChanged = destinationChanged || to != m.to
			m.to = to
			rm.setPathSpelling(to, relative)
		}
		movedFromTo[m.from.normalized] = m.to.normalized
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
	rm.rebuildBasenameToPath(nil)
	rm.rebuildAssetBasenameToPath()

	return &dirMoveMaps{
		rm:                rm,
		beforePaths:       beforePaths,
		preMoveNoteRoots:  preMoveNoteRoots,
		preMoveAssetRoots: preMoveAssetRoots,
		movedFromTo:       movedFromTo,
		movedNodeIDs:      movedNodeIDs,
	}, nil
}

// moveBasenameSpace is the note or asset view of the pre- and post-move
// resolution state used for root-priority decisions.
type moveBasenameSpace struct {
	nodeType  NodeType
	counts    map[string]int
	preRoots  map[string]logicalPath
	unique    map[string]logicalPath
	rootPaths map[string]logicalPath
}

func (dm *dirMoveMaps) basenameSpace(isAsset bool) moveBasenameSpace {
	if isAsset {
		return moveBasenameSpace{NodeTypeAsset, dm.rm.assetBasenameCounts, dm.preMoveAssetRoots, dm.rm.assetBasenameToPath, dm.rm.assetRootBasenameToPath}
	}
	return moveBasenameSpace{NodeTypeNote, dm.rm.basenameCounts, dm.preMoveNoteRoots, dm.rm.basenameToPath, dm.rm.rootBasenameToPath}
}

func (s moveBasenameSpace) key(path string) string {
	if s.nodeType == NodeTypeAsset {
		return assetBasenameKey(path)
	}
	return basenameKey(path)
}

// resolvesAfterMoveTo reports whether a basename link with key bk resolves to
// path after the move, in build's order: the unique name, then the root file.
// A name shared only by subdirectory files does not resolve (ADR 0037).
func (s moveBasenameSpace) resolvesAfterMoveTo(bk, path string) bool {
	if resolved, ok := s.unique[bk]; ok {
		return resolved == logicalPathOf(path)
	}
	resolved, ok := s.rootPaths[bk]
	return ok && resolved == logicalPathOf(path)
}

// rootPriorityChanged reports whether a basename link with key bk may resolve
// differently after the move: the name collides and a root file does not
// decide it both before and after.
func (s moveBasenameSpace) rootPriorityChanged(bk string) bool {
	return s.counts[bk] > 1 && !(hasRootInPathSet(bk, s.preRoots) && hasRootInPathSet(bk, s.rootPaths))
}

// collectIncomingRewritesForDir scans edges that target any moved node from external
// sources and decides which need rewriting based on basename/path resolution.
func collectIncomingRewritesForDir(db dbExecer, moves []moveInfo, dm *dirMoveMaps) ([]rewriteEntry, error) {
	nodeIDs := make([]int64, 0, len(moves))
	nodeIDFromPath := make(map[int64]string, len(moves))
	nodeIDToPath := make(map[int64]string, len(moves))
	nodeIDIsAsset := make(map[int64]bool, len(moves))
	for _, m := range moves {
		nodeIDs = append(nodeIDs, m.nodeID)
		nodeIDFromPath[m.nodeID] = m.from.normalized
		nodeIDToPath[m.nodeID] = m.to.normalized
		nodeIDIsAsset[m.nodeID] = m.isAsset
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
		rewriteLinkTypeSQL, rewriteLinkTypeArgs := linkTypeSQLIn("e.link_type", rewriteLinkTypes)
		query := fmt.Sprintf(
			`SELECT e.id, e.raw_link, e.wiki_syntax, e.link_type, e.line_start, sn.path, sn.id, e.in_table, e.target_id
			 FROM edges e JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
			 WHERE e.target_id IN (%s) AND %s`,
			placeholders(len(batch)),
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

			if dm.rm.nearest != nil {
				if isBasenameRawLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable) {
					continue
				}
				re.newRawLink, err = shortestMovedPathLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable, re.sourcePath, logicalPathOf(toPath), dm.rm, true)
				if err != nil {
					rows.Close()
					return nil, err
				}
				if re.newRawLink == re.rawLink {
					continue
				}
			} else {
				if isBasenameRawLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable) {
					space := dm.basenameSpace(nodeIDIsAsset[targetID])
					if space.resolvesAfterMoveTo(space.key(nodeIDFromPath[targetID]), toPath) {
						continue
					}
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

// collectCollateralRewritesForDir finds basename links to non-moved nodes whose
// resolution flips because of root-priority changes after the directory move.
// In a pure directory rename, file basenames are unchanged so basenameCounts stay
// constant; collateral rewrites still fire when a file moves between a
// subdirectory and the vault root (changing hasRootInPathSet).
func collectCollateralRewritesForDir(db dbExecer, moves []moveInfo, dm *dirMoveMaps) ([]rewriteEntry, error) {
	if dm.rm.nearest != nil {
		return nil, nil
	}
	var collateralRewrites []rewriteEntry
	for _, isAsset := range []bool{false, true} {
		space := dm.basenameSpace(isAsset)
		affected := make(map[string]bool)
		for _, m := range moves {
			if m.isAsset != isAsset {
				continue
			}
			if bk := space.key(m.to.normalized); space.rootPriorityChanged(bk) {
				affected[bk] = true
			}
		}
		crs, err := queryCollateralRewrites(db, space, affected, dm.movedNodeIDs)
		if err != nil {
			return nil, err
		}
		collateralRewrites = append(collateralRewrites, crs...)
	}
	return collateralRewrites, nil
}

func collectMarkdownPathRewrites(db dbExecer, dm *dirMoveMaps) ([]rewriteEntry, error) {
	edges, err := indexedMarkdownPathEdges(db, dm.rm.mode)
	if err != nil {
		return nil, err
	}
	var rewrites []rewriteEntry
	for _, edge := range edges {
		if edge.linkType != LinkTypeMarkdown || edge.targetType != NodeTypeNote ||
			dm.movedNodeIDs[edge.sourceID] || dm.movedNodeIDs[edge.targetID] {
			continue
		}
		if dm.markdownPathTakingMovedNote(edge.sourcePath, edge.sourcePath, edge.link, edge.link) == (logicalPath{}) {
			continue
		}
		rewrite := edge.rewriteEntry
		raw, err := shortestMovedPathLink(edge.rawLink, edge.wikiSyntax, edge.linkType, edge.inTable, edge.sourcePath, edge.target, dm.rm, dm.rm.nearest != nil)
		if err != nil {
			return nil, err
		}
		rewrite.newRawLink = raw
		rewrites = append(rewrites, rewrite)
	}
	return rewrites, nil
}

func (dm *dirMoveMaps) markdownPathTakingMovedNote(beforeSource, afterSource logicalPath, original, candidate linkOccur) logicalPath {
	after := dm.rm.markdownPathChoice(afterSource, candidate)
	if dm.movedNodeIDs[dm.rm.pathToID[after.target]] {
		before := dm.beforePaths.markdownPathChoice(beforeSource, original)
		if before.retargetedByPriority(after) {
			return after.target
		}
	}
	return logicalPath{}
}

func (dm *dirMoveMaps) protectMovedMarkdownPath(beforeSource, afterSource, expected logicalPath, original linkOccur, planned string) (string, error) {
	candidate := original
	if planned != "" {
		tail, ok := markdownRawLinkTail(planned, dm.rm.mode)
		if !ok {
			return "", nil
		}
		candidate, ok = markdownDestinationOccur(planned[tail.start:tail.end], planned, LinkTypeMarkdown, original.lineStart)
		if !ok {
			return "", nil
		}
	}
	if dm.rm.markdownPathChoice(afterSource, candidate).target == expected {
		return "", nil
	}
	before := dm.beforePaths.markdownPathChoice(beforeSource, original)
	_, targetMoved := dm.movedFromTo[before.target.normalized]
	if !targetMoved && dm.markdownPathTakingMovedNote(beforeSource, afterSource, original, candidate) == (logicalPath{}) {
		return "", nil
	}
	return shortestMovedPathLink(original.rawLink, original.wikiSyntax, original.linkType, original.inTable, afterSource, expected, dm.rm, dm.rm.nearest != nil)
}

// buildMovedFileRewrites reads each moved note from disk and computes its outgoing
// link rewrites. Assets have no outgoing links and are omitted.
func buildMovedFileRewrites(db dbExecer, linkKeys []string, moves []moveInfo, dm *dirMoveMaps, needDiskMove bool) ([]movedFileRewrite, error) {
	linkMaps := movedLinkMaps{
		movedFromTo:   dm.movedFromTo,
		assetPathToID: dm.rm.assetPathToID,
		notes:         dm.basenameSpace(false),
		assets:        dm.basenameSpace(true),
		resolve:       dm.rm,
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
		content, info, err := readRewriteFile(diskPath)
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
		links := parseLinksWithLinkKeys(source, linkKeys, dm.rm.mode).Links
		var targets map[movedEdgeKey]string
		var lines []string
		plannedDefinitions := make(map[int]bool)
		for _, link := range links {
			if !isPathLinkType(link.linkType) {
				continue
			}
			outside := isLinkEscaping(m.from.normalized, link)
			switch link.linkType {
			case LinkTypeFrontmatterPath:
				if outside {
					if err := validateMovedOutsideRawPath(m, link); err != nil {
						return nil, err
					}
				}
				continue
			case LinkTypeMarkdownReference:
				line := link.referenceDefinitionLine
				if outside && link.isRelative && !plannedDefinitions[line] {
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
			if !outside && (link.isBasename || link.target != "") {
				if targets == nil {
					targets, err = loadMovedEdgeTargets(db, m.nodeID)
					if err != nil {
						return nil, err
					}
				}
				preMoveTargetPath = targets[movedEdgeKey{link.rawLink, link.lineStart, link.inTable, link.wikiSyntax}]
			}
			rewrite, ok, err := rewriteMovedOutgoingLink(link, m.from.normalized, m.to.normalized, preMoveTargetPath, linkMaps, dm.rm.mode)
			if err != nil {
				return nil, err
			}
			if link.linkType == LinkTypeMarkdown && preMoveTargetPath != "" {
				target := preMoveTargetPath
				if moved, exists := dm.movedFromTo[target]; exists {
					target = moved
				}
				expected := logicalPathOf(target)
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
func loadMovedEdgeTargets(db dbExecer, sourceID int64) (map[movedEdgeKey]string, error) {
	typeSQL, typeArgs := linkTypeSQLIn("e.link_type", rewriteLinkTypes)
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
		var line sql.NullInt64
		var inTable int
		if err := rows.Scan(&rawLink, &line, &inTable, &wikiSyntax, &path); err != nil {
			return nil, err
		}
		// Only rows with a line number and a 0 or 1 table flag can match a body link.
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
func queryCollateralRewrites(db dbExecer, space moveBasenameSpace, keys map[string]bool, movedNodeIDs map[int64]bool) ([]rewriteEntry, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rewriteLinkTypeSQL, rewriteLinkTypeArgs := linkTypeSQLIn("e.link_type", rewriteLinkTypes)
	rows, err := db.Query(fmt.Sprintf(
		`SELECT e.id, e.raw_link, e.wiki_syntax, e.link_type, e.line_start, sn.path, sn.id, e.in_table, tn.path, tn.id
		 FROM edges e
		 JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		 JOIN nodes tn ON tn.id = e.target_id AND tn.type = ? AND tn.exists_flag = 1
		 WHERE %s`, rewriteLinkTypeSQL),
		append([]any{space.nodeType}, rewriteLinkTypeArgs...)...)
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
		if !keys[space.key(targetPath)] {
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
		re.newRawLink = rewriteRawLink(re.rawLink, re.wikiSyntax, re.linkType, targetPath, WikilinkStrict, nil, re.inTable)
		result = append(result, re)
	}
	return result, rows.Err()
}
