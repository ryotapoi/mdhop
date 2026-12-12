package core

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type movedLinkMaps struct {
	movedFromTo map[string]string
	resolve     *resolveMaps
}

func (rm *resolveMaps) resolvesIndexedBasename(source, path vaultpath.Path, raw, syntax string, kind linkmodel.LinkType, inTable bool) bool {
	if !kind.UsesWikiBasename() {
		return false
	}
	link, ok := linkparse.IndexedOccurrence(raw, syntax, "", kind, inTable, rm.mode)
	if !ok || !link.IsBasename() || link.IsSelfLink() {
		return false
	}
	got, _, err := resolveExistingLink(source, link, rm)
	return err == nil && got == path
}

// rewriteMovedOutgoingLink decides the rewrite for an outgoing link in a moved
// note using only already-collected paths and post-move resolution information.
// preMoveTargetPath is empty when the caller could not resolve an edge target.
func rewriteMovedOutgoingLink(link linkOccur, from, to, preMoveTargetPath string, maps movedLinkMaps, mode linkmodel.WikilinkMode) (outgoingRewrite, bool, error) {
	if !link.LinkType().PathChecked() || link.LinkType().HasReferenceDefinition() {
		return outgoingRewrite{}, false, nil
	}
	if maps.resolve != nil && maps.resolve.mode.UsesNearestBasename() {
		if link.IsBasename() {
			return outgoingRewrite{}, false, nil
		}
		if preMoveTargetPath != "" {
			target, moved := maps.movedFromTo[preMoveTargetPath]
			if !moved {
				target = preMoveTargetPath
				if !link.IsRelative() {
					return outgoingRewrite{}, false, nil
				}
				resolved, _, err := resolveExistingLink(vaultpath.Normalize(to), link, maps.resolve)
				if err == nil && resolved == vaultpath.Normalize(target) {
					return outgoingRewrite{}, false, nil
				}
			}
			expected := vaultpath.Normalize(target)
			raw, err := shortestMovedPathLink(link.RawLink(), link.WikiSyntax(), link.LinkType(), link.InTable(), vaultpath.Normalize(to), expected, maps.resolve, true)
			if err != nil || raw == link.RawLink() {
				return outgoingRewrite{}, false, err
			}
			rewrite := newOutgoingRewrite(link, raw)
			rewrite.targetPath = expected
			return rewrite, true, nil
		}
	}
	if link.IsBasename() {
		if preMoveTargetPath == "" {
			return outgoingRewrite{}, false, nil
		}

		postMoveTargetPath := preMoveTargetPath
		if newPath, ok := maps.movedFromTo[preMoveTargetPath]; ok {
			postMoveTargetPath = newPath
		}

		if maps.resolve != nil {
			resolved, _, err := resolveExistingLink(vaultpath.Normalize(to), link, maps.resolve)
			if err == nil && resolved == vaultpath.Normalize(postMoveTargetPath) {
				return outgoingRewrite{}, false, nil
			}
		}
		return newOutgoingRewrite(link, rewriteMovedVaultLink(link.RawLink(), link.WikiSyntax(), link.LinkType(), postMoveTargetPath, mode, maps.resolve, link.InTable())), true, nil
	}

	// Move preserves existing source-relative outgoing links as an intentional
	// exception to vault-relative rewrites.
	if link.IsRelative() {
		newRawLink, err := rewriteOutgoingRelativeLink(link.RawLink(), link.WikiSyntax(), link.LinkType(), from, to, maps, preMoveTargetPath, mode, link.InTable())
		if err != nil {
			return outgoingRewrite{}, false, err
		}
		if newRawLink == link.RawLink() {
			return outgoingRewrite{}, false, nil
		}
		return newOutgoingRewrite(link, newRawLink), true, nil
	}

	if link.Target() == "" || preMoveTargetPath == "" {
		return outgoingRewrite{}, false, nil
	}
	if newPath, ok := maps.movedFromTo[preMoveTargetPath]; ok {
		return newOutgoingRewrite(link, rewriteMovedVaultLink(link.RawLink(), link.WikiSyntax(), link.LinkType(), newPath, mode, maps.resolve, link.InTable())), true, nil
	}
	return outgoingRewrite{}, false, nil
}

func rewriteMovedVaultLink(raw, syntax string, kind linkmodel.LinkType, target string, mode linkmodel.WikilinkMode, rm *resolveMaps, table bool) string {
	if mode != linkmodel.WikilinkStrict || !kind.IsWikilink() {
		return rewriteRawLink(raw, syntax, kind, target, mode, rm, table)
	}
	spelling := vaultpath.TrimMarkdownExtension(target)
	if suffix := strictMovedWikilinkSuffix(target, spelling, rm); suffix != "" {
		spelling += suffix
		if vaultpath.NeedsLeadingSlash(spelling) {
			spelling = "/" + spelling
		}
	}
	return rewriteWikilinkPath(raw, syntax, kind, spelling, table)
}

func strictMovedWikilinkSuffix(target, stem string, rm *resolveMaps) string {
	if vaultpath.TrimMarkdownExtension(stem) == stem {
		return ""
	}
	suffix := target[len(stem):]
	resolved, _, _ := rm.lookupPath(vaultpath.Normalize(stem))
	if resolved != vaultpath.Normalize(target) {
		suffix += ".md"
	}
	return suffix
}

func shortestMovedPathLink(raw, syntax string, kind linkmodel.LinkType, table bool, source, target vaultpath.Path, rm *resolveMaps, allowRelative bool) (string, error) {
	markdown := kind.IsInlineMarkdown()
	path := vaultpath.TrimMarkdownExtension(target.String())
	var tail markdownInlineTail
	var fragment string
	if markdown {
		var ok bool
		tail, ok = linkparse.MarkdownRawLinkTail(raw, rm.mode)
		if !ok {
			return "", diagnostic.Errorf("cannot preserve Markdown destination while rewriting %q", raw)
		}
		var original string
		original, fragment, _ = linkparse.MarkdownDestination(raw[tail.Start:tail.End])
		if path != target.String() && strings.HasSuffix(strings.ToLower(original), ".md") {
			path = target.String()
		}
	}

	spellings := movedPathSpellings(source, path, markdown, allowRelative)
	if path != target.String() {
		spellings = append(spellings, movedPathSpellings(source, target.String(), markdown, allowRelative)...)
	}
	var best string
	for _, spelling := range spellings {
		var candidate string
		var link linkOccur
		var ok bool
		if markdown {
			destination := linkparse.EncodeMarkdownDestination(spelling, fragment)
			candidate = tail.Rewrite(raw, destination)
			link, ok = linkparse.MarkdownOccurrence(destination, candidate, kind, 0)
			if ok && resolveLinkPath(source, link).SelfFallback != (vaultpath.Path{}) {
				continue
			}
		} else {
			candidate = rewriteWikilinkPath(raw, syntax, kind, spelling, table)
			if candidate == "" {
				continue
			}
			link, ok = linkparse.WikiOccurrence(candidate, rewrittenWikilinkSyntax(raw, syntax, candidate, table), 0, table)
		}
		if !ok || link.IsBasename() || best != "" && len(best) <= len(candidate) {
			continue
		}
		resolved, _, err := resolveExistingLink(source, link, rm)
		if err == nil && resolved == target {
			best = candidate
		}
	}
	if best == "" {
		return "", diagnostic.Errorf("cannot preserve link %q in %s to %s", raw, source, target)
	}
	return best, nil
}

func movedPathSpellings(source vaultpath.Path, target string, markdown, allowRelative bool) []string {
	absolute := target
	if markdown || vaultpath.NeedsLeadingSlash(target) {
		absolute = "/" + target
	}
	candidates := []string{absolute}
	if !allowRelative {
		return candidates
	}
	relative, err := filepath.Rel(filepath.Dir(source.String()), target)
	if err != nil {
		return candidates
	}
	relative = filepath.ToSlash(relative)
	if relative == ".." {
		relative = "../"
	} else if !markdown && !linkparse.IsRelativePath(relative) {
		relative = "./" + relative
	}
	return append(candidates, relative)
}

func newOutgoingRewrite(link linkOccur, newRawLink string) outgoingRewrite {
	return outgoingRewrite{
		inTable:    link.InTable(),
		rawLink:    link.RawLink(),
		wikiSyntax: link.WikiSyntax(),
		newRawLink: newRawLink,
		linkType:   link.LinkType(),
		lineStart:  link.LineStart(),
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

func parseRelativeLink(rawLink, wikiSyntax string, linkType linkmodel.LinkType, mode linkmodel.WikilinkMode, table ...bool) (relativeLinkParts, bool) {
	switch linkType.Syntax() {
	case linkmodel.WikiSyntax:
		parts := linkparse.SplitWikilinkParts(rawLink, wikiSyntax, table...)
		return relativeLinkParts{prefix: "[[", target: parts.Target, suffix: parts.Subpath + parts.Alias + "]]", stripMovedMD: true}, true
	case linkmodel.MarkdownSyntax:
		tail, ok := linkparse.MarkdownRawLinkTail(rawLink, mode)
		if !ok {
			return relativeLinkParts{}, false
		}
		return markdownRelativeLinkParts(rawLink, tail.Start, tail.End), true
	default:
		return relativeLinkParts{}, false
	}
}

func markdownRelativeLinkParts(raw string, start, end int) relativeLinkParts {
	target, fragment, _ := linkparse.MarkdownDestination(raw[start:end])
	return relativeLinkParts{prefix: raw[:start], target: target, suffix: linkparse.EncodeMarkdownDestination("", fragment) + raw[end:], preserveMD: strings.HasSuffix(strings.ToLower(target), ".md")}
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
func rewriteOutgoingRelativeLink(rawLink, wikiSyntax string, linkType linkmodel.LinkType, from, to string, maps movedLinkMaps, preMoveTargetPath string, mode linkmodel.WikilinkMode, table ...bool) (string, error) {
	parts, ok := parseRelativeLink(rawLink, wikiSyntax, linkType, mode, table...)
	if !ok {
		return rawLink, nil
	}
	return rewriteOutgoingRelativeParts(rawLink, wikiSyntax, linkType, parts, from, to, maps.movedFromTo, preMoveTargetPath, maps.resolve, table...)
}

func rewriteOutgoingRelativeParts(rawLink, wikiSyntax string, linkType linkmodel.LinkType, parts relativeLinkParts, from, to string, movedFromTo map[string]string, preMoveTargetPath string, rm *resolveMaps, table ...bool) (string, error) {
	var rel string
	escapeTarget := parts.target
	if !linkType.UsesMarkdownDestination() {
		escapeTarget = vaultpath.TrimMarkdownExtension(escapeTarget)
	}
	if _, err := resolution.SourceRelativeDestination(from, escapeTarget); err != nil {
		var err error
		rel, err = rebaseOutsideRelativePath(parts.target, from, to)
		if err != nil {
			return "", err
		}
		if rel == parts.target {
			return rawLink, nil
		}
	} else {
		resolvedTarget := vaultpath.Normalize(filepath.Join(filepath.Dir(from), parts.target)).String()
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
		if _, err := resolution.SourceRelativeDestination(to, rel); err != nil {
			return "", fmt.Errorf("rewritten link would escape vault: %s", rawLink)
		}
		if _, err := resolution.VaultDestination(rel); err == nil {
			rel = "./" + rel
		}
		if parts.preserveMD {
			if !strings.HasSuffix(strings.ToLower(rel), ".md") {
				rel += ".md"
			}
		} else {
			stem := strings.TrimSuffix(rel, ".md")
			if targetMoved && parts.stripMovedMD && rm != nil && rm.mode == linkmodel.WikilinkStrict {
				if suffix := strictMovedWikilinkSuffix(movedTarget, vaultpath.TrimMarkdownExtension(movedTarget), rm); suffix != "" {
					stem = vaultpath.TrimMarkdownExtension(rel) + suffix
				}
			}
			rel = stem
		}
	}
	if linkType.UsesMarkdownDestination() {
		rel = linkparse.EncodeMarkdownComponent(rel)
	} else {
		wikiParts := linkparse.SplitWikilinkParts(rawLink, wikiSyntax, table...)
		if !linkparse.WikilinkRepresentable(rel, wikiParts.SyntaxSubpath, wikiParts.Alias, linkType) || len(table) > 0 && table[0] && wikiParts.Alias != "" && !linkparse.TableWikiAliasSafe(rel+wikiParts.Subpath) {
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
	if _, err := resolution.VaultDestination(start); err != nil {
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
	_, pathErr := resolution.VaultDestination(rel)
	switch {
	case rel == "..":
		rel += "/"
	case pathErr == nil:
		rel = "./" + rel
	}
	if vaultpath.TrimMarkdownExtension(rel) != rel && vaultpath.TrimMarkdownExtension(target) == target {
		rel += "/"
	}
	return rel, nil
}
