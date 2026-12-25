package core

import (
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type moveReferenceSource struct {
	lines   []string
	links   map[occurrenceKey]linkOccur
	planned map[int]bool
}

func rewriteMovedOutsideReference(raw string, line int, move moveInfo) (rewriteEntry, bool, error) {
	_, def, _ := linkparse.ReferenceDefinition(raw)
	kind := linkmodel.MarkdownReference
	parts := markdownRelativeLinkParts(def.Raw, def.Start, def.End)
	replacement, err := rewriteOutgoingRelativeParts(def.Raw, "", kind, parts, move.from.String(), move.to.String(), nil, "", nil, false)
	if err != nil || replacement == def.Raw {
		return rewriteEntry{}, false, err
	}
	return rewriteEntry{rawLink: def.Raw, newRawLink: replacement, linkType: kind, lineStart: line}, true, nil
}

func planMoveReferenceRewrites(diskPaths *vaultDiskPathResolver, db indexdb.Querier, dm *dirMoveMaps, moved []movedFileRewrite, collect bool) ([]rewriteEntry, map[vaultpath.Path]rewriteFileSnapshot, error) {
	movedSources := make(map[string]*movedFileRewrite, len(moved))
	for i := range moved {
		movedSources[moved[i].move.from.String()] = &moved[i]
	}
	sources := make(map[vaultpath.Path]moveReferenceSource)
	externalSnapshots := make(map[vaultpath.Path]rewriteFileSnapshot)
	var external []rewriteEntry
	err := validateFrontmatterPathEdges(db, dm.rm, dm.movedFromTo, func(edge pathGuardEdge, afterSource, afterTarget string) (bool, error) {
		if edge.sourcePath == afterSource && edge.targetPath == afterTarget {
			occ, ok := linkparse.MarkdownOccurrence(edge.referenceTarget, edge.rawLink, edge.linkType, edge.lineStart)
			path := vaultpath.Normalize(afterSource)
			if !ok || dm.markdownPathTakingMovedNote(path, path, occ, occ) == (vaultpath.Path{}) {
				return false, nil
			}
		}
		movedFile := movedSources[edge.sourcePath]
		sourcePath := vaultpath.Normalize(edge.sourcePath)
		source, ok := sources[sourcePath]
		if !ok {
			var content []byte
			if movedFile != nil {
				content = movedFile.original
			} else {
				path, err := diskPaths.existingPath(sourcePath)
				if err != nil {
					return false, err
				}
				original, info, err := mutation.ReadRewriteFile(path)
				if err != nil {
					return false, err
				}
				externalSnapshots[sourcePath] = rewriteFileSnapshot{content: original, info: info}
				content = original
			}
			text := string(content)
			source = moveReferenceSource{strings.Split(text, "\n"), make(map[occurrenceKey]linkOccur), make(map[int]bool)}
			for _, link := range linkparse.Parse(text, nil, dm.rm.mode).Links {
				if link.LinkType().HasReferenceDefinition() {
					source.links[link.Key()] = link
				}
			}
			sources[sourcePath] = source
		}

		key := occurrenceKey{Line: edge.lineStart, Raw: edge.rawLink, Kind: edge.linkType.String(), InTable: edge.inTable}
		link, ok := source.links[key]
		if !ok || link.ReferenceTarget() != edge.referenceTarget {
			return false, nil
		}
		line := link.ReferenceDefinitionLine()
		_, def, _ := linkparse.ReferenceDefinition(source.lines[line-1])
		if !def.ParenthesizedTitle {
			return false, nil
		}

		rootDestination := rewriteMarkdownDestination(def.Destination(), afterTarget, dm.rm)
		rootReplacement := def.Raw[:def.Start] + rootDestination + def.Raw[def.End:]
		replacement := rootReplacement
		if movedFile != nil && link.IsRelative() {
			parts := markdownRelativeLinkParts(def.Raw, def.Start, def.End)
			var err error
			replacement, err = rewriteOutgoingRelativeParts(def.Raw, "", linkmodel.MarkdownReference, parts, edge.sourcePath, afterSource, dm.movedFromTo, edge.targetPath, nil, false)
			if err != nil {
				return false, err
			}
		}
		_, rewritten, _ := linkparse.ReferenceDefinition(replacement)
		candidate, ok := linkparse.MarkdownOccurrence(rewritten.Destination(), edge.rawLink, edge.linkType, edge.lineStart)
		if !ok || candidate.Subpath() != link.Subpath() {
			return false, nil
		}
		resolved, err := resolveFrontmatterPathDry(afterSource, candidate, dm.rm)
		if err == nil && resolved != afterTarget && replacement != rootReplacement &&
			dm.markdownPathTakingMovedNote(vaultpath.Normalize(edge.sourcePath), vaultpath.Normalize(afterSource), link, candidate) != (vaultpath.Path{}) {
			replacement = rootReplacement
			_, rewritten, _ = linkparse.ReferenceDefinition(replacement)
			candidate, ok = linkparse.MarkdownOccurrence(rewritten.Destination(), edge.rawLink, edge.linkType, edge.lineStart)
			if !ok || candidate.Subpath() != link.Subpath() {
				return false, nil
			}
			resolved, err = resolveFrontmatterPathDry(afterSource, candidate, dm.rm)
		}
		if err != nil || resolved != afterTarget {
			return false, nil
		}
		if !collect || source.planned[line] {
			return true, nil
		}
		source.planned[line] = true
		if movedFile != nil {
			movedFile.outRewrites = append(movedFile.outRewrites, rewriteEntry{
				rawLink: def.Raw, newRawLink: replacement, linkType: edge.linkType, lineStart: line,
			})
		} else {
			external = append(external, rewriteEntry{
				rawLink: def.Raw, newRawLink: replacement, linkType: edge.linkType, lineStart: line,
				sourcePath: sourcePath, sourceID: edge.sourceID,
			})
		}
		return true, nil
	})
	return external, externalSnapshots, err
}
