package core

import (
	"database/sql"
	"fmt"
	"maps"
	"os"
	"strings"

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

// dirMoveMaps captures the resolveMaps state before and after applying directory move
// path adjustments, used for root-priority decisions during link rewrite.
type dirMoveMaps struct {
	rm                *resolveMaps
	beforePaths       *resolveMaps
	preMoveNoteRoots  map[vaultpath.NoteKey]vaultpath.Path
	preMoveAssetRoots map[vaultpath.AssetBasenameKey]vaultpath.Path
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
type moveBasenameSpace[K comparable] struct {
	nodeType  linkmodel.NodeType
	counts    map[K]int
	preRoots  map[K]vaultpath.Path
	unique    map[K]vaultpath.Path
	rootPaths map[K]vaultpath.Path
}

func (dm *dirMoveMaps) noteBasenameSpace() moveBasenameSpace[vaultpath.NoteKey] {
	return moveBasenameSpace[vaultpath.NoteKey]{linkmodel.NodeTypeNote, dm.rm.basenameCounts, dm.preMoveNoteRoots, dm.rm.basenameToPath, dm.rm.rootBasenameToPath}
}

func (dm *dirMoveMaps) assetBasenameSpace() moveBasenameSpace[vaultpath.AssetBasenameKey] {
	return moveBasenameSpace[vaultpath.AssetBasenameKey]{linkmodel.NodeTypeAsset, dm.rm.assetBasenameCounts, dm.preMoveAssetRoots, dm.rm.assetBasenameToPath, dm.rm.assetRootBasenameToPath}
}

func (dm *dirMoveMaps) basenameStillResolves(from, to vaultpath.Path, isAsset bool) bool {
	if isAsset {
		return dm.assetBasenameSpace().resolvesAfterMoveTo(vaultpath.AssetBasename(from), to)
	}
	return dm.noteBasenameSpace().resolvesAfterMoveTo(vaultpath.NoteBasename(from), to)
}

// resolvesAfterMoveTo reports whether a basename link with key bk resolves to
// path after the move, in build's order: the unique name, then the root file.
func (s moveBasenameSpace[K]) resolvesAfterMoveTo(bk K, path vaultpath.Path) bool {
	if resolved, ok := s.unique[bk]; ok {
		return resolved == path
	}
	resolved, ok := s.rootPaths[bk]
	return ok && resolved == path
}

// rootPriorityChanged reports whether a basename link with key bk may resolve
// differently after the move: the name collides and a root file does not
// decide it both before and after.
func (s moveBasenameSpace[K]) rootPriorityChanged(bk K) bool {
	return s.counts[bk] > 1 && !(hasRootInPathSet(bk, s.preRoots) && hasRootInPathSet(bk, s.rootPaths))
}

// collectIncomingRewritesForDir scans edges that target any moved node from external
// sources and decides which need rewriting based on basename/path resolution.
func collectIncomingRewritesForDir(db dbExecer, moves []moveInfo, dm *dirMoveMaps) ([]rewriteEntry, error) {
	nodeIDs := make([]int64, 0, len(moves))
	nodeIDFromPath := make(map[int64]vaultpath.Path, len(moves))
	nodeIDToPath := make(map[int64]string, len(moves))
	nodeIDIsAsset := make(map[int64]bool, len(moves))
	for _, m := range moves {
		nodeIDs = append(nodeIDs, m.nodeID)
		nodeIDFromPath[m.nodeID] = m.from
		nodeIDToPath[m.nodeID] = m.to.String()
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
				re.newRawLink, err = shortestMovedPathLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable, re.sourcePath, vaultpath.Normalize(toPath), dm.rm, true)
				if err != nil {
					rows.Close()
					return nil, err
				}
				if re.newRawLink == re.rawLink {
					continue
				}
			} else {
				if isBasenameRawLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable) &&
					dm.basenameStillResolves(nodeIDFromPath[targetID], vaultpath.Normalize(toPath), nodeIDIsAsset[targetID]) {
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

// collectCollateralRewritesForDir finds basename links to non-moved nodes whose
// resolution flips because of root-priority changes after the directory move.
// In a pure directory rename, file basenames are unchanged so basenameCounts stay
// constant; collateral rewrites still fire when a file moves between a
// subdirectory and the vault root (changing hasRootInPathSet).
func collectCollateralRewritesForDir(db dbExecer, moves []moveInfo, dm *dirMoveMaps) ([]rewriteEntry, error) {
	if dm.rm.nearest != nil {
		return nil, nil
	}
	notes, err := collectCollateralRewritesForSpace(db, moves, dm.movedNodeIDs, dm.noteBasenameSpace(), vaultpath.NoteBasename)
	if err != nil {
		return nil, err
	}
	assets, err := collectCollateralRewritesForSpace(db, moves, dm.movedNodeIDs, dm.assetBasenameSpace(), vaultpath.AssetBasename)
	if err != nil {
		return nil, err
	}
	return append(notes, assets...), nil
}

func collectCollateralRewritesForSpace[K comparable](db dbExecer, moves []moveInfo, movedNodeIDs map[int64]bool, space moveBasenameSpace[K], key func(vaultpath.Path) K) ([]rewriteEntry, error) {
	affected := make(map[K]bool)
	assets := space.nodeType == linkmodel.NodeTypeAsset
	for _, m := range moves {
		if m.isAsset != assets {
			continue
		}
		if basename := key(m.to); space.rootPriorityChanged(basename) {
			affected[basename] = true
		}
	}
	return queryCollateralRewrites(db, space.nodeType, affected, movedNodeIDs, key)
}

func collectMarkdownPathRewrites(db dbExecer, dm *dirMoveMaps) ([]rewriteEntry, error) {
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
		raw, err := shortestMovedPathLink(edge.rawLink, edge.wikiSyntax, edge.linkType, edge.inTable, edge.sourcePath, edge.target, dm.rm, dm.rm.nearest != nil)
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
		tail, ok := markdownRawLinkTail(planned, dm.rm.mode)
		if !ok {
			return "", nil
		}
		candidate, ok = markdownDestinationOccur(planned[tail.start:tail.end], planned, linkmodel.Markdown, original.lineStart)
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
	return shortestMovedPathLink(original.rawLink, original.wikiSyntax, original.linkType, original.inTable, afterSource, expected, dm.rm, dm.rm.nearest != nil)
}

// buildMovedFileRewrites reads each moved note from disk and computes its outgoing
// link rewrites. Assets have no outgoing links and are omitted.
func buildMovedFileRewrites(db dbExecer, linkKeys []string, moves []moveInfo, dm *dirMoveMaps, needDiskMove bool) ([]movedFileRewrite, error) {
	linkMaps := movedLinkMaps{
		movedFromTo:   dm.movedFromTo,
		assetPathToID: dm.rm.assetPathToID,
		notes:         dm.noteBasenameSpace(),
		assets:        dm.assetBasenameSpace(),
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
		links := parseLinksWithLinkKeys(source, linkKeys, dm.rm.mode).Links
		var targets map[movedEdgeKey]string
		var lines []string
		plannedDefinitions := make(map[int]bool)
		for _, link := range links {
			if !link.linkType.PathChecked() {
				continue
			}
			outside := isLinkEscaping(m.from.String(), link)
			switch {
			case link.linkType.IsRawPath():
				if outside {
					if err := validateMovedOutsideRawPath(m, link); err != nil {
						return nil, err
					}
				}
				continue
			case link.linkType.HasReferenceDefinition():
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
			rewrite, ok, err := rewriteMovedOutgoingLink(link, m.from.String(), m.to.String(), preMoveTargetPath, linkMaps, dm.rm.mode)
			if err != nil {
				return nil, err
			}
			if link.linkType.IsInlineMarkdown() && preMoveTargetPath != "" {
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
func queryCollateralRewrites[K comparable](db dbExecer, nodeType linkmodel.NodeType, keys map[K]bool, movedNodeIDs map[int64]bool, key func(vaultpath.Path) K) ([]rewriteEntry, error) {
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
