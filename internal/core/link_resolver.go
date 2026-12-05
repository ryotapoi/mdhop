package core

import (
	"fmt"
	"strings"
)

type linkResolverBackend[T any] interface {
	resolveSelf(sourcePath logicalPath, link linkOccur) (T, string, error)
	resolveTag(link linkOccur) (T, string, error)
	resolvePath(resolved logicalPath, link linkOccur) (T, string, error)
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

func (r dryLinkResolver) resolvePath(resolved logicalPath, link linkOccur) (logicalPath, string, error) {
	if path, _, ok := r.rm.lookupPath(resolved); ok {
		return path, link.subpath, nil
	}
	return logicalPath{}, link.subpath, nil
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
	// Self-link: [[#Heading]]
	if link.target == "" && link.subpath != "" {
		return backend.resolveSelf(sourcePath, link)
	}

	// Tag or frontmatter tag
	if isTagLinkType(link.linkType) {
		return backend.resolveTag(link)
	}

	if isLinkEscaping(sourcePath.normalized, link) {
		return zero, "", fmt.Errorf("%w: %s in %s", ErrLinkEscapesVault, link.rawLink, sourcePath)
	}

	if link.isRelative || strings.HasPrefix(link.target, "/") {
		return backend.resolvePath(resolveToVaultRelative(sourcePath.normalized, link), link)
	}
	if link.isBasename {
		return backend.resolveBasename(sourcePath, link.target, link)
	}
	return backend.resolvePath(logicalPathOf(link.target), link)
}

func isLinkEscaping(sourcePath string, link linkOccur) bool {
	if link.isRelative {
		return escapesVault(sourcePath, link.target)
	}
	return !link.isBasename && pathEscapesVault(link.target)
}
