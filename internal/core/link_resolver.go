package core

import (
	"github.com/ryotapoi/mdhop/internal/resolution"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type linkPath = resolution.Destination

func resolveExistingLink(source vaultpath.Path, link linkOccur, rm *resolveMaps) (vaultpath.Path, string, error) {
	validated, err := rm.paths().Validate(source, link)
	if err != nil {
		return vaultpath.Path{}, "", err
	}
	target := validated.Result()
	return target.Path, target.Subpath, nil
}

func resolveLinkPath(source vaultpath.Path, link linkOccur) linkPath {
	destination, _ := resolution.LinkDestination(source, link)
	return destination
}

func markdownLinkPath(source vaultpath.Path, target string) linkPath {
	return resolution.MarkdownDestination(source, target)
}

func resolveToVaultRelative(source string, link linkOccur) vaultpath.Path {
	return resolution.VaultRelative(source, link.Target(), link.IsRelative())
}

func linkDestinationError(source vaultpath.Path, link linkOccur) error {
	_, err := resolution.LinkDestination(source, link)
	return err
}

func unresolvedPathName(path linkPath) string {
	return path.PhantomName()
}
