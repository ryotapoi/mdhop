package core

import (
	"errors"

	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func noteBasenameCandidates(key vaultpath.NoteKey, rm *resolveMaps) []string {
	return rm.paths().NoteCandidates(key)
}

func assetBasenameCandidates(key vaultpath.AssetBasenameKey, rm *resolveMaps) []string {
	return rm.paths().AssetCandidates(key)
}

func parseValidatedIndexNote(source vaultpath.Path, content string, cfg MetaConfig, rm *resolveMaps) (parseResult, error) {
	parsed := parseIndexNote(source, content, cfg.LinkKeys, rm.mode)
	return parsed, validateParsedLinks(source, parsed.Links, rm)
}

func validateParsedLinks(sourcePath vaultpath.Path, links []linkOccur, rm *resolveMaps) error {
	for _, link := range links {
		if err := validateParsedLink(sourcePath.String(), link, rm); err != nil {
			return err
		}
	}
	return nil
}

func validateParsedLink(sourcePath string, link linkOccur, rm *resolveMaps) error {
	_, err := rm.paths().Validate(vaultpath.Normalize(sourcePath), link)
	return err
}

func ambiguousCandidates(name string, rm *resolveMaps) []string {
	_, err := rm.paths().LookupBasename(vaultpath.Path{}, name)
	var ambiguous *resolution.AmbiguousBasename
	if errors.As(err, &ambiguous) {
		return ambiguous.Paths()
	}
	return nil
}
