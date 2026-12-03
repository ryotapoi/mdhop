package core

import (
	"fmt"
	"path/filepath"
	"strings"
)

type linkResolverBackend[T any] interface {
	resolveSelf(sourcePath logicalPath, link linkOccur) (T, string, error)
	resolveTag(link linkOccur) (T, string, error)
	resolvePath(resolved logicalPath, link linkOccur) (T, string, error)
	resolveBasename(target string, link linkOccur) (T, string, error)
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

func (r dryLinkResolver) resolveBasename(target string, link linkOccur) (logicalPath, string, error) {
	if path, _, ok := r.rm.lookupBasename(target); ok {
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

	target := link.target

	// Relative path resolution: ./Target or ../Root
	if link.isRelative {
		if escapesVault(sourcePath.normalized, target) {
			return zero, "", fmt.Errorf("%w: %s in %s", ErrLinkEscapesVault, link.rawLink, sourcePath)
		}
		resolved := logicalPathOf(filepath.Join(filepath.Dir(sourcePath.normalized), target))
		return backend.resolvePath(resolved, link)
	}

	// Vault-absolute path escape check (defense-in-depth).
	if !link.isBasename && pathEscapesVault(target) {
		return zero, "", fmt.Errorf("%w: %s in %s", ErrLinkEscapesVault, link.rawLink, sourcePath)
	}

	// Absolute path (/ prefix, markdown link only): /sub/B.md → sub/B.md
	if strings.HasPrefix(target, "/") {
		stripped := strings.TrimPrefix(target, "/")
		return backend.resolvePath(logicalPathOf(stripped), link)
	}

	// Basename resolution (wikilink and markdown)
	if link.isBasename {
		return backend.resolveBasename(target, link)
	}

	// Remaining vault-relative paths.
	return backend.resolvePath(logicalPathOf(target), link)
}
