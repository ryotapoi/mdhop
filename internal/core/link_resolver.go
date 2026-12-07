package core

import (
	"fmt"
	"strings"
)

type linkResolverBackend[T any] interface {
	resolveSelf(sourcePath logicalPath, link linkOccur) (T, string, error)
	resolveTag(link linkOccur) (T, string, error)
	resolvePath(path linkPath, link linkOccur) (T, string, error)
	resolveBasename(sourcePath logicalPath, target string, link linkOccur) (T, string, error)
}

// dryLinkResolver resolves only existing note and asset paths without creating
// phantom or tag nodes.
type dryLinkResolver struct {
	rm *resolveMaps
}

func (r dryLinkResolver) resolveSelf(sourcePath logicalPath, link linkOccur) (logicalPath, string, error) {
	return sourcePath, link.subpath, nil
}

func (r dryLinkResolver) resolveTag(link linkOccur) (logicalPath, string, error) {
	return logicalPath{}, "", nil
}

func (r dryLinkResolver) resolvePath(destination linkPath, link linkOccur) (logicalPath, string, error) {
	if path, _, ok := r.rm.lookupLinkPath(destination); ok {
		return path, link.subpath, nil
	}
	return logicalPath{}, link.subpath, nil
}

func isMarkdownPathLink(kind LinkType) bool {
	return kind == LinkTypeMarkdown || kind == LinkTypeMarkdownReference
}

type linkPath struct {
	explicitNote logicalPath
	fallback     logicalPath
	selfFallback logicalPath
}

func resolveLinkPath(source logicalPath, link linkOccur) linkPath {
	if isMarkdownPathLink(link.linkType) {
		if link.subpath != "" && strings.EqualFold(link.target, ".md") {
			return linkPath{explicitNote: resolveToVaultRelative(source.normalized, link), selfFallback: source}
		}
		return markdownLinkPath(source, link.target)
	}
	return linkPath{fallback: resolveToVaultRelative(source.normalized, link)}
}

func markdownLinkPath(source logicalPath, target string) linkPath {
	link := linkOccur{target: target, isRelative: markdownTargetIsRelative(target)}
	explicit := resolveToVaultRelative(source.normalized, link)
	fallback := legacyMarkdownPath(source, target)
	if fallback == (logicalPath{}) {
		fallback = explicit
	}
	return linkPath{explicitNote: explicit, fallback: fallback}
}

func legacyMarkdownPath(source logicalPath, target string) logicalPath {
	link := linkOccur{target: normalizeBasename(target), isRelative: markdownTargetIsRelative(target)}
	if isLinkEscaping(source.normalized, link) {
		return logicalPath{}
	}
	return resolveToVaultRelative(source.normalized, link)
}

func markdownTargetIsRelative(target string) bool {
	return target != "" && !strings.HasPrefix(target, "/")
}

func (link linkOccur) isSelfLink() bool {
	return link.target == "" && link.subpath != ""
}

func (r dryLinkResolver) resolveBasename(sourcePath logicalPath, target string, link linkOccur) (logicalPath, string, error) {
	if path, _, ok := r.rm.lookupBasename(sourcePath, target); ok {
		return path, link.subpath, nil
	}
	return logicalPath{}, link.subpath, nil
}

// resolveLinkWithBackend owns the link-kind dispatch order. Backends provide
// storage-specific lookups while preserving the shared resolution semantics.
func resolveLinkWithBackend[T any](sourcePath logicalPath, link linkOccur, backend linkResolverBackend[T]) (T, string, error) {
	var zero T
	if link.isSelfLink() {
		return backend.resolveSelf(sourcePath, link)
	}

	// Tag or frontmatter tag
	if isTagLinkType(link.linkType) {
		return backend.resolveTag(link)
	}

	if isLinkEscaping(sourcePath.normalized, link) {
		return zero, "", fmt.Errorf("%w: %s in %s", ErrLinkEscapesVault, link.rawLink, sourcePath)
	}

	if link.isBasename && !link.isRelative && !strings.HasPrefix(link.target, "/") {
		return backend.resolveBasename(sourcePath, link.target, link)
	}
	return backend.resolvePath(resolveLinkPath(sourcePath, link), link)
}

func isLinkEscaping(sourcePath string, link linkOccur) bool {
	if link.isRelative {
		return escapesVault(sourcePath, link.target)
	}
	return !link.isBasename && pathEscapesVault(link.target)
}
