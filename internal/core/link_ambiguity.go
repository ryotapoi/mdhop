package core

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

// isAmbiguousBasenameLink checks if a basename link is ambiguous.
// Returns true if the basename has multiple files AND there is no root-level file.
// When a root-level file exists, the basename link resolves to it (root-priority rule).
// Checks note basenames first, then asset basenames (separate key spaces).
func isAmbiguousBasenameLink(target string, rm *resolveMaps) bool {
	if rm.nearest != nil {
		return false
	}
	noteKey := vaultpath.MatchNoteBasename(target)
	if rm.basenameCounts[noteKey] > 1 {
		return !hasRootInPathSet(noteKey, rm.rootBasenameToPath)
	}
	if rm.basenameCounts[noteKey] == 1 {
		return false
	}
	assetKey := vaultpath.MatchAssetBasename(target)
	if rm.assetBasenameCounts[assetKey] > 1 {
		return !hasRootInPathSet(assetKey, rm.assetRootBasenameToPath)
	}
	return false
}

// ambiguousCandidates returns sorted candidate paths for an ambiguous basename link.
// Must only be called when isAmbiguousBasenameLink returns true.
func ambiguousCandidates(target string, rm *resolveMaps) []string {
	noteKey := vaultpath.MatchNoteBasename(target)
	if rm.basenameCounts[noteKey] > 1 {
		return noteBasenameCandidates(noteKey, rm)
	}
	return assetBasenameCandidates(vaultpath.MatchAssetBasename(target), rm)
}

func noteBasenameCandidates(bk vaultpath.NoteKey, rm *resolveMaps) []string {
	var paths []string
	for _, candidates := range rm.pathSet {
		for actual, spelling := range candidates {
			if actual.String() == spelling && vaultpath.NoteBasename(actual) == bk {
				paths = append(paths, actual.String())
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func assetBasenameCandidates(abk vaultpath.AssetBasenameKey, rm *resolveMaps) []string {
	var paths []string
	for _, candidates := range rm.assetPathSet {
		for actual := range candidates {
			if vaultpath.AssetBasename(actual) == abk {
				paths = append(paths, actual.String())
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func parseValidatedIndexNote(source vaultpath.Path, content string, cfg MetaConfig, rm *resolveMaps) (parseResult, error) {
	parsed := parseIndexNote(source, content, cfg.LinkKeys, rm.mode)
	return parsed, validateParsedLinks(source, parsed.Links, rm)
}

// validateParsedLinks checks path links for vault escape and ambiguous
// basenames against rm, returning the first error (same logic as build's
// inline validation). Used by add/update/move/move_dir before edge creation;
// the map-based resolveLink falls back to phantom on unresolved basenames,
// so ambiguity must be rejected here.
func validateParsedLinks(sourcePath vaultpath.Path, links []linkOccur, rm *resolveMaps) error {
	for _, link := range links {
		if err := validateParsedLink(sourcePath.String(), link, rm); err != nil {
			return err
		}
	}
	return nil
}

// validateParsedLink checks one parsed link for vault escapes and ambiguous
// basenames, returning an error that identifies its cause through the existing
// sentinel errors.
func validateParsedLink(sourcePath string, link linkOccur, rm *resolveMaps) error {
	if !link.linkType.PathChecked() {
		return nil
	}
	if isLinkEscaping(sourcePath, link) {
		return fmt.Errorf("%w: %s in %s", ErrLinkEscapesVault, link.rawLink, sourcePath)
	}
	if link.isBasename && isAmbiguousBasenameLink(link.target, rm) {
		candidates := ambiguousCandidates(link.target, rm)
		return fmt.Errorf("%w: %s in %s (candidates: %s)", ErrAmbiguousLink, link.target, sourcePath, strings.Join(candidates, ", "))
	}
	return nil
}
