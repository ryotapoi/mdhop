package core

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type moveContentPlan struct {
	source, destination vaultpath.Path
	id                  int64
	info                os.FileInfo
	original            []byte
	content             *[]byte
	overlaps            *[]markdownOverlap
	replacements        map[occurrenceKey][]*string
}

type sharedMoveOrigin struct {
	alias    *sharedIndexedRewrite
	source   vaultpath.Path
	original []byte
	targets  []indexedRewriteTarget
}

func agreeSharedMoveContent(db indexdb.Querier, linkKeys []string, dm *dirMoveMaps, external []preparedFileRewrite, entries []rewriteEntry, moved []movedFileRewrite, origins []sharedMoveOrigin) error {
	var groups [][]moveContentPlan
	bySignature := make(map[fileSignature][]int)
	add := func(plan moveContentPlan) {
		signature := signatureOf(plan.info)
		for _, i := range bySignature[signature] {
			if os.SameFile(groups[i][0].info, plan.info) {
				groups[i] = append(groups[i], plan)
				return
			}
		}
		bySignature[signature] = append(bySignature[signature], len(groups))
		groups = append(groups, []moveContentPlan{plan})
	}
	externalReplacements := make(map[vaultpath.Path]map[occurrenceKey][]*string)
	for i := range external {
		file := &external[i]
		replacements := make(map[occurrenceKey][]*string)
		for j := range file.entries {
			entry := &file.entries[j]
			key := entry.key()
			replacements[key] = append(replacements[key], &entry.newRawLink)
		}
		externalReplacements[file.path] = replacements
		add(moveContentPlan{file.path, file.path, file.entries[0].sourceID, file.info, file.original, &file.candidate, &file.markdownOverlaps, replacements})
	}
	for i := range moved {
		file := &moved[i]
		if len(file.outRewrites) == 0 {
			continue
		}
		add(plannedMovedContent(file))
	}
	passive := make([][]sharedMoveOrigin, len(groups))
	for _, origin := range origins {
		for _, i := range bySignature[signatureOf(origin.alias.info)] {
			if os.SameFile(groups[i][0].info, origin.alias.info) {
				passive[i] = append(passive[i], origin)
				break
			}
		}
	}
	for i, group := range groups {
		first := group[0]
		conflict := slices.IndexFunc(group[1:], func(other moveContentPlan) bool { return !bytes.Equal(*first.content, *other.content) })
		if conflict < 0 && len(passive[i]) == 0 {
			continue
		}
		agreed, err := chooseSharedMoveContent(db, linkKeys, dm, group, passive[i])
		if err != nil {
			return err
		}
		if agreed {
			continue
		}
		return fmt.Errorf("conflicting link rewrites for shared file at %s and %s", first.source, group[conflict+1].source)
	}
	for i := range entries {
		entry := &entries[i]
		replacements := externalReplacements[entry.sourcePath]
		key := entry.key()
		entry.newRawLink = *replacements[key][0]
		replacements[key] = replacements[key][1:]
	}
	return nil
}

func plannedMovedContent(file *movedFileRewrite) moveContentPlan {
	replacements := make(map[occurrenceKey][]*string)
	for i := range file.outRewrites {
		entry := &file.outRewrites[i]
		key := occurrenceKey{Line: entry.lineStart, Raw: entry.rawLink, Kind: entry.linkType.String(), InTable: entry.inTable, WikiSyntax: entry.wikiSyntax}
		replacements[key] = append(replacements[key], &entry.newRawLink)
	}
	return moveContentPlan{file.move.from, file.move.to, file.move.nodeID, file.info, file.original, &file.content, &file.markdownOverlaps, replacements}
}

func chooseSharedMoveContent(db indexdb.Querier, linkKeys []string, dm *dirMoveMaps, group []moveContentPlan, passive []sharedMoveOrigin) (bool, error) {
	indexedTargets := make(map[int64][]indexedRewriteTarget, len(group))
	for _, member := range group {
		targets, err := existingRewriteTargets(db, member.id)
		if err != nil {
			return false, err
		}
		indexedTargets[member.id] = targets
	}
	candidates := slices.Clone(group)
	for _, member := range group {
		if candidate, ok := vaultQualifiedMoveContent(member, dm.rm); ok {
			candidates = append(candidates, candidate)
		}
	}
	var passiveConflict error
	for _, candidate := range candidates {
		valid := true
		for _, member := range group {
			if bytes.Equal(*member.content, *candidate.content) {
				continue
			}
			if !bytes.Equal(member.original, candidate.original) || len(member.replacements) != len(candidate.replacements) {
				valid = false
				break
			}
			for key, replacements := range member.replacements {
				if len(replacements) != len(candidate.replacements[key]) {
					valid = false
					break
				}
			}
			if !valid {
				break
			}
			alias := sharedIndexedRewrite{
				indexedFile:            indexedFile{id: member.id, path: member.destination},
				indexedRewriteSnapshot: indexedRewriteSnapshot{content: *candidate.content},
			}
			if validateSharedMoveRewrite(linkKeys, dm, member.source, alias, member.original, indexedTargets[member.id]) != nil {
				valid = false
				break
			}
		}
		for _, origin := range passive {
			if !valid || origin.alias.isAsset {
				continue
			}
			alias := *origin.alias
			alias.content = *candidate.content
			if err := validateSharedMoveRewrite(linkKeys, dm, origin.source, alias, origin.original, origin.targets); err != nil {
				if passiveConflict == nil {
					passiveConflict = err
				}
				valid = false
			}
		}
		if valid {
			for _, member := range group {
				if bytes.Equal(*member.content, *candidate.content) {
					continue
				}
				*member.content = *candidate.content
				*member.overlaps = *candidate.overlaps
				for key, replacements := range member.replacements {
					for i, replacement := range replacements {
						*replacement = *candidate.replacements[key][i]
					}
				}
			}
			for _, origin := range passive {
				origin.alias.content = *candidate.content
			}
			return true, nil
		}
	}
	return false, passiveConflict
}

func vaultQualifiedMoveContent(member moveContentPlan, rm *resolveMaps) (moveContentPlan, bool) {
	var entries []rewriteEntry
	var changed bool
	for key, replacements := range member.replacements {
		for _, current := range replacements {
			replacement := *current
			kind := linkmodel.Parse(key.Kind)
			var link linkOccur
			switch {
			case kind.IsWikilink():
				syntax := rewrittenWikilinkSyntax(key.Raw, key.WikiSyntax, replacement, key.InTable)
				link, _ = linkparse.WikiOccurrence(replacement, syntax, key.Line, key.InTable)
			case kind.IsInlineMarkdown():
				if tail, ok := linkparse.MarkdownRawLinkTail(replacement, rm.mode); ok {
					link, _ = linkparse.MarkdownOccurrence(replacement[tail.Start:tail.End], replacement, kind, key.Line)
				}
			}
			if link.Target() != "" {
				target, _, err := resolveExistingLink(member.destination, link, rm)
				if err == nil && target != (vaultpath.Path{}) {
					qualified, err := shortestMovedPathLink(key.Raw, key.WikiSyntax, kind, key.InTable, member.destination, target, rm, false)
					if err != nil {
						return moveContentPlan{}, false
					}
					changed = changed || replacement != qualified
					replacement = qualified
				}
			}
			entries = append(entries, rewriteEntry{
				rawLink: key.Raw, newRawLink: replacement, wikiSyntax: key.WikiSyntax,
				lineStart: key.Line, linkType: kind, inTable: key.InTable, sourcePath: member.source,
			})
		}
	}
	if !changed {
		return moveContentPlan{}, false
	}
	candidate, err := rewriteContentCandidate(member.original, entries, rm.mode)
	if err != nil {
		return moveContentPlan{}, false
	}
	member.content = &candidate.content
	member.overlaps = &candidate.markdownOverlaps
	member.replacements = make(map[occurrenceKey][]*string, len(member.replacements))
	for i := range entries {
		key := entries[i].key()
		member.replacements[key] = append(member.replacements[key], &entries[i].newRawLink)
	}
	return member, true
}

func prepareSharedMoveRewrites(diskPaths *vaultDiskPathResolver, db indexdb.Querier, linkKeys []string, dm *dirMoveMaps, moves []moveInfo, needDiskMove bool, external []preparedFileRewrite, entries []rewriteEntry, moved []movedFileRewrite) ([]sharedIndexedRewrite, error) {
	if !dm.rm.mode.UsesNearestBasename() {
		return nil, nil
	}
	rewrites := append(plannedFileRewrites(external), plannedMovedFileRewrites(moved, needDiskMove)...)
	if len(rewrites) == 0 {
		return nil, nil
	}
	written := make(map[vaultpath.Path]indexedRewriteSnapshot, len(rewrites))
	for _, rewrite := range rewrites {
		written[rewrite.Path] = indexedRewriteSnapshot{info: rewrite.Info, content: rewrite.Content}
	}
	beforeRename := *dm.rm
	if needDiskMove {
		beforeRename.pathToID = maps.Clone(dm.rm.pathToID)
		beforeRename.assetPathToID = maps.Clone(dm.rm.assetPathToID)
		for _, move := range moves {
			ids := beforeRename.pathToID
			if move.isAsset {
				ids = beforeRename.assetPathToID
			}
			delete(ids, move.to)
			ids[move.from] = move.nodeID
		}
	}
	aliases, err := indexedRewriteAliases(diskPaths, &beforeRename, written)
	if err != nil {
		return nil, err
	}
	reused := make(map[int64]bool)
	for _, note := range moved {
		if note.reusesDestinationContent() {
			reused[note.move.nodeID] = true
		}
	}
	aliases = slices.DeleteFunc(aliases, func(alias sharedIndexedRewrite) bool {
		return reused[alias.id]
	})
	movesByID := make(map[int64]moveInfo, len(moves))
	for _, move := range moves {
		movesByID[move.nodeID] = move
	}
	origins := make([]sharedMoveOrigin, 0, len(aliases))
	for i := range aliases {
		alias := &aliases[i]
		origin := sharedMoveOrigin{alias: alias, source: alias.path}
		if moved, ok := movesByID[alias.id]; ok {
			origin.source = moved.from
			alias.path = moved.to
		}
		if !alias.isAsset {
			origin.original, err = disk.ReadFile(alias.fullPath)
			if err != nil {
				return nil, err
			}
			origin.targets, err = existingRewriteTargets(db, alias.id)
			if err != nil {
				return nil, err
			}
		}
		if moved, ok := movesByID[alias.id]; ok {
			alias.fullPath = moved.toDisk
			alias.spelling = dm.rm.originalPath(alias.path)
		}
		origins = append(origins, origin)
	}
	if err := agreeSharedMoveContent(db, linkKeys, dm, external, entries, moved, origins); err != nil {
		return nil, err
	}
	return aliases, nil
}

func validateSharedMoveRewrite(linkKeys []string, dm *dirMoveMaps, source vaultpath.Path, alias sharedIndexedRewrite, original []byte, targets []indexedRewriteTarget) error {
	byLink := make(map[occurrenceKey]indexedRewriteTarget, len(targets))
	for _, edge := range targets {
		byLink[edge.link] = edge
	}
	before := linkparse.Parse(string(original), linkKeys, dm.rm.mode).Links
	after := linkparse.Parse(string(alias.content), linkKeys, dm.rm.mode).Links
	discard := func(link linkOccur) bool { return !link.LinkType().PathChecked() }
	before = slices.DeleteFunc(before, discard)
	after = slices.DeleteFunc(after, discard)
	if len(before) != len(after) {
		return fmt.Errorf("move would change link occurrences in shared note %s", source)
	}
	verified := make(map[occurrenceKey]bool, len(byLink))
	for i, link := range before {
		candidate := after[i]
		if candidate.Key().Kind != link.Key().Kind || candidate.LineStart() != link.LineStart() || candidate.InTable() != link.InTable() || candidate.Subpath() != link.Subpath() ||
			link.IsBasename() != candidate.IsBasename() || link.IsBasename() && candidate.RawLink() != link.RawLink() {
			return diagnostic.Errorf("move would change link %q in shared note %s", link.RawLink(), source)
		}
		if linkDestinationError(source, link) != nil && resolveToVaultRelative(source.String(), link) != resolveToVaultRelative(alias.path.String(), candidate) {
			return diagnostic.Errorf("move would change the outside destination of %q in shared note %s", link.RawLink(), source)
		}
		if edge, ok := byLink[link.Key()]; ok {
			if err := validateRewrittenTarget(source.String(), alias.path.String(), edge, candidate, dm.rm, dm.movedFromTo); err != nil {
				return err
			}
			verified[link.Key()] = true
		}
	}
	if len(verified) != len(byLink) {
		return fmt.Errorf("move could not verify indexed links in shared note %s", source)
	}
	return nil
}
