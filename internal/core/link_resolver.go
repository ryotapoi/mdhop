package core

import (
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type linkResolverBackend[T any] interface {
	resolveSelf(sourcePath vaultpath.Path, link linkOccur) (T, string, error)
	resolveTag(link linkOccur) (T, string, error)
	resolvePath(path linkPath, link linkOccur) (T, string, error)
	resolveBasename(sourcePath vaultpath.Path, target string, link linkOccur) (T, string, error)
}

// dryLinkResolver resolves only existing note and asset paths without creating
// phantom or tag nodes.
type dryLinkResolver struct {
	rm *resolveMaps
}

func (r dryLinkResolver) resolveSelf(sourcePath vaultpath.Path, link linkOccur) (vaultpath.Path, string, error) {
	return sourcePath, link.subpath, nil
}

func (r dryLinkResolver) resolveTag(link linkOccur) (vaultpath.Path, string, error) {
	return vaultpath.Path{}, "", nil
}

func (r dryLinkResolver) resolvePath(destination linkPath, link linkOccur) (vaultpath.Path, string, error) {
	if path, _, ok := r.rm.lookupLinkPath(destination); ok {
		return path, link.subpath, nil
	}
	return vaultpath.Path{}, link.subpath, nil
}

func isMarkdownPathLink(kind linkmodel.LinkType) bool {
	return kind.UsesMarkdownDestination()
}

type linkPath struct {
	explicitNote vaultpath.Path
	fallback     vaultpath.Path
	selfFallback vaultpath.Path
}

func resolveLinkPath(source vaultpath.Path, link linkOccur) linkPath {
	if isMarkdownPathLink(link.linkType) {
		if link.subpath != "" && strings.EqualFold(link.target, ".md") {
			return linkPath{explicitNote: resolveToVaultRelative(source.String(), link), selfFallback: source}
		}
		return markdownLinkPath(source, link.target)
	}
	return linkPath{fallback: resolveToVaultRelative(source.String(), link)}
}

func markdownLinkPath(source vaultpath.Path, target string) linkPath {
	link := linkOccur{target: target, isRelative: markdownTargetIsRelative(target)}
	explicit := resolveToVaultRelative(source.String(), link)
	fallback := legacyMarkdownPath(source, target)
	if fallback == (vaultpath.Path{}) {
		fallback = explicit
	}
	return linkPath{explicitNote: explicit, fallback: fallback}
}

func legacyMarkdownPath(source vaultpath.Path, target string) vaultpath.Path {
	link := linkOccur{target: vaultpath.TrimMarkdownExtension(target), isRelative: markdownTargetIsRelative(target)}
	if isLinkEscaping(source.String(), link) {
		return vaultpath.Path{}
	}
	return resolveToVaultRelative(source.String(), link)
}

func markdownTargetIsRelative(target string) bool {
	return target != "" && !strings.HasPrefix(target, "/")
}

func (link linkOccur) isSelfLink() bool {
	return link.target == "" && link.subpath != ""
}

func (r dryLinkResolver) resolveBasename(sourcePath vaultpath.Path, target string, link linkOccur) (vaultpath.Path, string, error) {
	if path, _, ok := r.rm.lookupBasename(sourcePath, target); ok {
		return path, link.subpath, nil
	}
	return vaultpath.Path{}, link.subpath, nil
}

// resolveLinkWithBackend owns the link-kind dispatch order. Backends provide
// storage-specific lookups while preserving the shared resolution semantics.
func resolveLinkWithBackend[T any](sourcePath vaultpath.Path, link linkOccur, backend linkResolverBackend[T]) (T, string, error) {
	var zero T
	if link.isSelfLink() {
		return backend.resolveSelf(sourcePath, link)
	}

	if link.linkType.IsTag() {
		return backend.resolveTag(link)
	}

	if isLinkEscaping(sourcePath.String(), link) {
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
