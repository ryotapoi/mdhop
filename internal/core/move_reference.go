package core

import (
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type moveReferenceSource struct {
	lines   []string
	links   map[occurrenceKey]linkOccur
	planned map[int]bool
}

func rewriteMovedOutsideReference(raw string, line int, move moveInfo) (outgoingRewrite, bool, error) {
	_, def, _ := referenceDefinition(raw)
	kind := linkmodel.MarkdownReference
	parts := markdownRelativeLinkParts(def.raw, def.start, def.end)
	replacement, err := rewriteOutgoingRelativeParts(def.raw, "", kind, parts, move.from.String(), move.to.String(), nil, "", nil)
	if err != nil || replacement == def.raw {
		return outgoingRewrite{}, false, err
	}
	return outgoingRewrite{rawLink: def.raw, newRawLink: replacement, linkType: kind, lineStart: line}, true, nil
}

func planMoveReferenceRewrites(diskPaths *vaultDiskPathResolver, db dbExecer, dm *dirMoveMaps, moved []movedFileRewrite, collect bool) ([]rewriteEntry, map[vaultpath.Path]rewriteFileSnapshot, error) {
	movedSources := make(map[string]*movedFileRewrite, len(moved))
	for i := range moved {
		movedSources[moved[i].move.from.String()] = &moved[i]
	}
	sources := make(map[vaultpath.Path]moveReferenceSource)
	externalSnapshots := make(map[vaultpath.Path]rewriteFileSnapshot)
	var external []rewriteEntry
	err := validateFrontmatterPathEdges(db, dm.rm, dm.movedFromTo, func(edge pathGuardEdge, afterSource, afterTarget string) (bool, error) {
		if edge.sourcePath == afterSource && edge.targetPath == afterTarget {
			occ, ok := markdownDestinationOccur(edge.referenceTarget, edge.rawLink, edge.linkType, edge.lineStart)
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
			for _, link := range parseLinksWithLinkKeys(text, nil, dm.rm.mode).Links {
				if link.linkType.HasReferenceDefinition() {
					source.links[link.key()] = link
				}
			}
			sources[sourcePath] = source
		}

		key := occurrenceKey{line: edge.lineStart, raw: edge.rawLink, kind: edge.linkType.String(), inTable: edge.inTable}
		link, ok := source.links[key]
		if !ok || link.referenceTarget != edge.referenceTarget {
			return false, nil
		}
		line := link.referenceDefinitionLine
		_, def, _ := referenceDefinition(source.lines[line-1])
		if !def.parenthesizedTitle {
			return false, nil
		}

		rootDestination := rewriteMarkdownDestination(def.destination(), afterTarget, dm.rm)
		rootReplacement := def.raw[:def.start] + rootDestination + def.raw[def.end:]
		replacement := rootReplacement
		if movedFile != nil && link.isRelative {
			parts := markdownRelativeLinkParts(def.raw, def.start, def.end)
			var err error
			replacement, err = rewriteOutgoingRelativeParts(def.raw, "", linkmodel.MarkdownReference, parts, edge.sourcePath, afterSource, dm.movedFromTo, edge.targetPath, nil)
			if err != nil {
				return false, err
			}
		}
		_, rewritten, _ := referenceDefinition(replacement)
		candidate, ok := markdownDestinationOccur(rewritten.destination(), edge.rawLink, edge.linkType, edge.lineStart)
		if !ok || candidate.subpath != link.subpath {
			return false, nil
		}
		resolved, err := resolveFrontmatterPathDry(afterSource, candidate, dm.rm)
		if err == nil && resolved != afterTarget && replacement != rootReplacement &&
			dm.markdownPathTakingMovedNote(vaultpath.Normalize(edge.sourcePath), vaultpath.Normalize(afterSource), link, candidate) != (vaultpath.Path{}) {
			replacement = rootReplacement
			_, rewritten, _ = referenceDefinition(replacement)
			candidate, ok = markdownDestinationOccur(rewritten.destination(), edge.rawLink, edge.linkType, edge.lineStart)
			if !ok || candidate.subpath != link.subpath {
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
			movedFile.outRewrites = append(movedFile.outRewrites, outgoingRewrite{
				rawLink: def.raw, newRawLink: replacement, linkType: edge.linkType, lineStart: line,
			})
		} else {
			external = append(external, rewriteEntry{
				rawLink: def.raw, newRawLink: replacement, linkType: edge.linkType, lineStart: line,
				sourcePath: sourcePath, sourceID: edge.sourceID,
			})
		}
		return true, nil
	})
	return external, externalSnapshots, err
}
