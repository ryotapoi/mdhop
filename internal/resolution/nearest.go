package resolution

import (
	"cmp"
	"strings"

	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func pickNearestBasename[T any](source vaultpath.Path, candidates []T, pathOf func(T) string) (T, bool) {
	var best T
	if len(candidates) == 0 {
		return best, false
	}
	best = candidates[0]
	if len(candidates) == 1 {
		return best, true
	}
	sourceParts := strings.Split(source.String(), "/")
	sourceDirs := sourceParts[:len(sourceParts)-1]
	bestParts := strings.Split(pathOf(best), "/")
	bestAncestor := sharedDirectories(sourceDirs, bestParts)
	for _, candidate := range candidates[1:] {
		parts := strings.Split(pathOf(candidate), "/")
		ancestor := sharedDirectories(sourceDirs, parts)
		if ancestor > bestAncestor || (ancestor == bestAncestor && compareDirectoryTraversal(parts[ancestor:], bestParts[ancestor:]) < 0) {
			best, bestParts, bestAncestor = candidate, parts, ancestor
		}
	}
	return best, true
}

func sharedDirectories(sourceDirs, parts []string) int {
	shared := 0
	for shared < min(len(sourceDirs), len(parts)-1) && sourceDirs[shared] == vaultpath.NFC(parts[shared]) {
		shared++
	}
	return shared
}

func compareDirectoryTraversal(a, b []string) int {
	for i := 0; i < min(len(a), len(b)); i++ {
		switch {
		case i == len(a)-1 && i < len(b)-1:
			return -1
		case i == len(b)-1 && i < len(a)-1:
			return 1
		}
		if order := cmp.Or(strings.Compare(vaultpath.MatchKey(a[i]), vaultpath.MatchKey(b[i])), strings.Compare(a[i], b[i])); order != 0 {
			return order
		}
	}
	return 0
}
