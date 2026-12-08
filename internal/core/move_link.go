package core

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

// movedLinkMaps is the post-move resolution information needed to decide an
// outgoing link rewrite. Its maps are read-only inputs.
type movedLinkMaps struct {
	movedFromTo   map[string]string
	assetPathToID map[logicalPath]int64
	notes         moveBasenameSpace
	assets        moveBasenameSpace
	resolve       *resolveMaps
}

// spaceOf returns the basename space that contains the post-move path.
func (maps movedLinkMaps) spaceOf(path string) moveBasenameSpace {
	if _, ok := maps.assetPathToID[logicalPathOf(path)]; ok {
		return maps.assets
	}
	return maps.notes
}

// rewriteMovedOutgoingLink decides the rewrite for an outgoing link in a moved
// note using only already-collected paths and post-move resolution information.
// preMoveTargetPath is empty when the caller could not resolve an edge target.
func rewriteMovedOutgoingLink(link linkOccur, from, to, preMoveTargetPath string, maps movedLinkMaps, mode WikilinkMode) (outgoingRewrite, bool, error) {
	if !isPathLinkType(link.linkType) || link.linkType == LinkTypeMarkdownReference {
		return outgoingRewrite{}, false, nil
	}
	if maps.resolve != nil && maps.resolve.nearest != nil {
		if link.isBasename {
			return outgoingRewrite{}, false, nil
		}
		if preMoveTargetPath != "" {
			target, moved := maps.movedFromTo[preMoveTargetPath]
			if !moved {
				target = preMoveTargetPath
				if !link.isRelative {
					return outgoingRewrite{}, false, nil
				}
				resolved, _, err := resolveLinkWithBackend(logicalPathOf(to), link, dryLinkResolver{rm: maps.resolve})
				if err == nil && resolved == logicalPathOf(target) {
					return outgoingRewrite{}, false, nil
				}
			}
			expected := logicalPathOf(target)
			raw, err := shortestMovedPathLink(link.rawLink, link.wikiSyntax, link.linkType, link.inTable, logicalPathOf(to), expected, maps.resolve, true)
			if err != nil || raw == link.rawLink {
				return outgoingRewrite{}, false, err
			}
			rewrite := newOutgoingRewrite(link, raw)
			rewrite.targetPath = expected
			return rewrite, true, nil
		}
	}
	if link.isBasename {
		if preMoveTargetPath == "" {
			return outgoingRewrite{}, false, nil
		}

		postMoveTargetPath := preMoveTargetPath
		if newPath, ok := maps.movedFromTo[preMoveTargetPath]; ok {
			postMoveTargetPath = newPath
		}

		space := maps.spaceOf(postMoveTargetPath)
		if space.resolvesAfterMoveTo(matchKey(link.target), postMoveTargetPath) {
			return outgoingRewrite{}, false, nil
		}
		return newOutgoingRewrite(link, rewriteMovedVaultLink(link.rawLink, link.wikiSyntax, link.linkType, postMoveTargetPath, mode, maps.resolve, link.inTable)), true, nil
	}

	// Move preserves existing source-relative outgoing links as an intentional
	// exception to vault-relative rewrites.
	if link.isRelative {
		newRawLink, err := rewriteOutgoingRelativeLink(link.rawLink, link.wikiSyntax, link.linkType, from, to, maps, preMoveTargetPath, mode, link.inTable)
		if err != nil {
			return outgoingRewrite{}, false, err
		}
		if newRawLink == link.rawLink {
			return outgoingRewrite{}, false, nil
		}
		return newOutgoingRewrite(link, newRawLink), true, nil
	}

	if link.target == "" || preMoveTargetPath == "" {
		return outgoingRewrite{}, false, nil
	}
	if newPath, ok := maps.movedFromTo[preMoveTargetPath]; ok {
		return newOutgoingRewrite(link, rewriteMovedVaultLink(link.rawLink, link.wikiSyntax, link.linkType, newPath, mode, maps.resolve, link.inTable)), true, nil
	}
	return outgoingRewrite{}, false, nil
}

func rewriteMovedVaultLink(raw, syntax string, kind LinkType, target string, mode WikilinkMode, rm *resolveMaps, table bool) string {
	if mode != WikilinkStrict || (kind != LinkTypeWikilink && kind != LinkTypeFrontmatterWikilink) {
		return rewriteRawLink(raw, syntax, kind, target, mode, rm, table)
	}
	spelling := buildRewritePath(target)
	if suffix := strictMovedWikilinkSuffix(target, spelling, rm); suffix != "" {
		spelling += suffix
		if isRootFile(spelling) {
			spelling = "/" + spelling
		}
	}
	return rewriteWikilinkPath(raw, syntax, kind, spelling, table)
}

func strictMovedWikilinkSuffix(target, stem string, rm *resolveMaps) string {
	if normalizeBasename(stem) == stem {
		return ""
	}
	suffix := target[len(stem):]
	resolved, _, _ := rm.lookupPath(logicalPathOf(stem))
	if resolved != logicalPathOf(target) {
		suffix += ".md"
	}
	return suffix
}

func shortestMovedPathLink(raw, syntax string, kind LinkType, table bool, source, target logicalPath, rm *resolveMaps, allowRelative bool) (string, error) {
	markdown := kind == LinkTypeMarkdown
	path := buildRewritePath(target.normalized)
	var tail markdownInlineTail
	var fragment string
	if markdown {
		var ok bool
		tail, ok = markdownRawLinkTail(raw, rm.mode)
		if !ok {
			return "", diagnostic.Errorf("cannot preserve Markdown destination while rewriting %q", raw)
		}
		var original string
		original, fragment, _ = markdownDestination(raw[tail.start:tail.end])
		if path != target.normalized && strings.HasSuffix(strings.ToLower(original), ".md") {
			path = target.normalized
		}
	}

	spellings := movedPathSpellings(source, path, markdown, allowRelative)
	if path != target.normalized {
		spellings = append(spellings, movedPathSpellings(source, target.normalized, markdown, allowRelative)...)
	}
	var best string
	for _, spelling := range spellings {
		var candidate string
		var link linkOccur
		var ok bool
		if markdown {
			destination := encodeMarkdownDestination(spelling, fragment)
			candidate = tail.rewrite(raw, destination)
			link, ok = markdownDestinationOccur(destination, candidate, kind, 0)
			if ok && resolveLinkPath(source, link).selfFallback != (logicalPath{}) {
				continue
			}
		} else {
			candidate = rewriteWikilinkPath(raw, syntax, kind, spelling, table)
			if candidate == "" {
				continue
			}
			link, ok = wikilinkOccurrence(candidate, rewrittenWikilinkSyntax(raw, syntax, candidate, table), 0, table)
		}
		if !ok || link.isBasename || best != "" && len(best) <= len(candidate) {
			continue
		}
		resolved, _, err := resolveLinkWithBackend(source, link, dryLinkResolver{rm: rm})
		if err == nil && resolved == target {
			best = candidate
		}
	}
	if best == "" {
		return "", diagnostic.Errorf("cannot preserve link %q in %s to %s", raw, source, target)
	}
	return best, nil
}

func movedPathSpellings(source logicalPath, target string, markdown, allowRelative bool) []string {
	absolute := target
	if markdown || !strings.Contains(target, "/") {
		absolute = "/" + target
	}
	candidates := []string{absolute}
	if !allowRelative {
		return candidates
	}
	relative, err := filepath.Rel(filepath.Dir(source.normalized), target)
	if err != nil {
		return candidates
	}
	relative = filepath.ToSlash(relative)
	if relative == ".." {
		relative = "../"
	} else if !markdown && !isRelativePath(relative) {
		relative = "./" + relative
	}
	return append(candidates, relative)
}

func newOutgoingRewrite(link linkOccur, newRawLink string) outgoingRewrite {
	return outgoingRewrite{
		inTable:    link.inTable,
		rawLink:    link.rawLink,
		wikiSyntax: link.wikiSyntax,
		newRawLink: newRawLink,
		linkType:   link.linkType,
		lineStart:  link.lineStart,
	}
}

// relativeLinkParts contains syntax-specific pieces needed by the common
// relative-link rewrite procedure. The target itself is always rewritten by
// the shared path calculation below; only wrappers and extension policy vary by type.
type relativeLinkParts struct {
	prefix       string
	target       string
	suffix       string
	preserveMD   bool
	stripMovedMD bool
}

func parseRelativeLink(rawLink, wikiSyntax string, linkType LinkType, mode WikilinkMode, table ...bool) (relativeLinkParts, bool) {
	switch linkType {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		parts := splitWikilinkParts(rawLink, wikiSyntax, table...)
		return relativeLinkParts{prefix: "[[", target: parts.target, suffix: parts.subpath + parts.alias + "]]", stripMovedMD: true}, true
	case LinkTypeMarkdown:
		tail, ok := markdownRawLinkTail(rawLink, mode)
		if !ok {
			return relativeLinkParts{}, false
		}
		return markdownRelativeLinkParts(rawLink, tail.start, tail.end), true
	default:
		return relativeLinkParts{}, false
	}
}

func markdownRelativeLinkParts(raw string, start, end int) relativeLinkParts {
	target, fragment, _ := markdownDestination(raw[start:end])
	return relativeLinkParts{prefix: raw[:start], target: target, suffix: encodeMarkdownDestination("", fragment) + raw[end:], preserveMD: strings.HasSuffix(strings.ToLower(target), ".md")}
}

func resolveMovedRelativeTarget(target string, movedFromTo map[string]string, stripMovedMD bool) string {
	if movedFromTo == nil {
		return target
	}
	keys := []string{target, target + ".md"}
	if !stripMovedMD {
		keys = append(keys, strings.TrimSuffix(target, ".md")+".md")
	}
	for _, key := range keys {
		if newTarget, ok := movedFromTo[key]; ok {
			if stripMovedMD {
				return strings.TrimSuffix(newTarget, ".md")
			}
			return newTarget
		}
	}
	return target
}

// rewriteOutgoingRelativeLink rewrites a relative link in the moved file
// from the old path perspective to the new path perspective.
// If the target also moved, it uses its new path.
func rewriteOutgoingRelativeLink(rawLink, wikiSyntax string, linkType LinkType, from, to string, maps movedLinkMaps, preMoveTargetPath string, mode WikilinkMode, table ...bool) (string, error) {
	parts, ok := parseRelativeLink(rawLink, wikiSyntax, linkType, mode, table...)
	if !ok {
		return rawLink, nil
	}
	return rewriteOutgoingRelativeParts(rawLink, wikiSyntax, linkType, parts, from, to, maps.movedFromTo, preMoveTargetPath, maps.resolve, table...)
}

func rewriteOutgoingRelativeParts(rawLink, wikiSyntax string, linkType LinkType, parts relativeLinkParts, from, to string, movedFromTo map[string]string, preMoveTargetPath string, rm *resolveMaps, table ...bool) (string, error) {
	var rel string
	escapeTarget := parts.target
	if !isMarkdownPathLink(linkType) {
		escapeTarget = normalizeBasename(escapeTarget)
	}
	if escapesVault(from, escapeTarget) {
		var err error
		rel, err = rebaseOutsideRelativePath(parts.target, from, to)
		if err != nil {
			return "", err
		}
		if rel == parts.target {
			return rawLink, nil
		}
	} else {
		resolvedTarget := NormalizePath(filepath.Join(filepath.Dir(from), parts.target))
		movedTarget, targetMoved := movedFromTo[preMoveTargetPath]
		targetMoved = preMoveTargetPath != "" && targetMoved
		if targetMoved {
			resolvedTarget = movedTarget
		} else {
			resolvedTarget = resolveMovedRelativeTarget(resolvedTarget, movedFromTo, parts.stripMovedMD)
		}

		path, err := filepath.Rel(filepath.Dir(to), resolvedTarget)
		if err != nil {
			return "", err
		}
		rel = filepath.ToSlash(path)
		if escapesVault(to, rel) {
			return "", fmt.Errorf("rewritten link would escape vault: %s", rawLink)
		}
		if !pathEscapesVault(rel) {
			rel = "./" + rel
		}
		if parts.preserveMD {
			if !strings.HasSuffix(strings.ToLower(rel), ".md") {
				rel += ".md"
			}
		} else {
			stem := strings.TrimSuffix(rel, ".md")
			if targetMoved && parts.stripMovedMD && rm != nil && rm.mode == WikilinkStrict {
				if suffix := strictMovedWikilinkSuffix(movedTarget, buildRewritePath(movedTarget), rm); suffix != "" {
					stem = buildRewritePath(rel) + suffix
				}
			}
			rel = stem
		}
	}
	if linkType == LinkTypeMarkdown || linkType == LinkTypeMarkdownReference {
		rel = encodeMarkdownComponent(rel)
	} else {
		wikiParts := splitWikilinkParts(rawLink, wikiSyntax, table...)
		if !wikilinkRepresentable(rel, wikiParts.syntaxSubpath, wikiParts.alias, linkType) || len(table) > 0 && table[0] && wikiParts.alias != "" && !tableWikiAliasSafe(rel+wikiParts.subpath) {
			return "", diagnostic.Errorf("cannot preserve wikilink destination while rewriting %q", rawLink)
		}
	}
	return parts.prefix + rel + parts.suffix, nil
}

func rebaseOutsideRelativePath(target, from, to string) (string, error) {
	fromDir, toDir := filepath.Dir(from), filepath.Dir(to)
	start := filepath.Join(fromDir, target)
	if filepath.Join(toDir, target) == start {
		return target, nil
	}

	var path string
	if pathEscapesVault(start) {
		toVault, err := filepath.Rel(toDir, ".")
		if err != nil {
			return "", err
		}
		path = filepath.Join(toVault, start)
	} else {
		rel, err := filepath.Rel(toDir, start)
		if err != nil {
			return "", err
		}
		path = rel
	}
	rel := filepath.ToSlash(path)
	switch {
	case rel == "..":
		rel += "/"
	case !pathEscapesVault(rel):
		rel = "./" + rel
	}
	if normalizeBasename(rel) != rel && normalizeBasename(target) == target {
		rel += "/"
	}
	return rel, nil
}
