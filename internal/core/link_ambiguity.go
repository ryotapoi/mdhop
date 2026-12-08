package core

import (
	"fmt"
	"sort"
	"strings"
)

// isAmbiguousBasenameLink checks if a basename link is ambiguous.
// Returns true if the basename has multiple files AND there is no root-level file.
// When a root-level file exists, the basename link resolves to it (root-priority rule).
// Checks note basenames first, then asset basenames (separate key spaces).
func isAmbiguousBasenameLink(target string, rm *resolveMaps) bool {
	if rm.nearest != nil {
		return false
	}
	lower := matchKey(target)
	// Check note namespace.
	if rm.basenameCounts[lower] > 1 {
		return !hasRootInPathSet(lower, rm.rootBasenameToPath)
	}
	if rm.basenameCounts[lower] == 1 {
		return false // unique note match
	}
	// Check asset namespace.
	if rm.assetBasenameCounts[lower] > 1 {
		return !hasRootInPathSet(lower, rm.assetRootBasenameToPath)
	}
	return false
}

// ambiguousCandidates returns sorted candidate paths for an ambiguous basename link.
// Must only be called when isAmbiguousBasenameLink returns true.
func ambiguousCandidates(target string, rm *resolveMaps) []string {
	lower := matchKey(target)
	if rm.basenameCounts[lower] > 1 {
		return noteBasenameCandidates(lower, rm)
	}
	return assetBasenameCandidates(lower, rm)
}

// noteBasenameCandidates returns the sorted note paths whose basename key is bk.
func noteBasenameCandidates(bk string, rm *resolveMaps) []string {
	var paths []string
	for _, candidates := range rm.pathSet {
		for actual, spelling := range candidates {
			if actual.normalized == spelling && basenameKey(actual.normalized) == bk {
				paths = append(paths, actual.normalized)
			}
		}
	}
	sort.Strings(paths)
	return paths
}

// assetBasenameCandidates returns the sorted asset paths whose asset basename key is abk.
func assetBasenameCandidates(abk string, rm *resolveMaps) []string {
	var paths []string
	for _, candidates := range rm.assetPathSet {
		for actual := range candidates {
			if assetBasenameKey(actual.normalized) == abk {
				paths = append(paths, actual.normalized)
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func parseValidatedIndexNote(source logicalPath, content string, cfg MetaConfig, rm *resolveMaps) (parseResult, error) {
	parsed := parseIndexNote(source, content, cfg.LinkKeys, rm.mode)
	return parsed, validateParsedLinks(source, parsed.Links, rm)
}

// validateParsedLinks checks path links for vault escape and ambiguous
// basenames against rm, returning the first error (same logic as build's
// inline validation). Used by add/update/move/move_dir before edge creation;
// the map-based resolveLink falls back to phantom on unresolved basenames,
// so ambiguity must be rejected here.
func validateParsedLinks(sourcePath logicalPath, links []linkOccur, rm *resolveMaps) error {
	for _, link := range links {
		if err := validateParsedLink(sourcePath.normalized, link, rm); err != nil {
			return err
		}
	}
	return nil
}

// validateParsedLink checks one parsed link for vault escapes and ambiguous
// basenames, returning an error that identifies its cause through the existing
// sentinel errors.
func validateParsedLink(sourcePath string, link linkOccur, rm *resolveMaps) error {
	if !isPathLinkType(link.linkType) {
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
