package core

import (
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func validateGlobPatterns(patterns []string) error {
	for _, p := range patterns {
		if strings.Contains(vaultpath.Normalize(p).String(), "[") {
			return fmt.Errorf("unsupported glob pattern (character class): %s", p)
		}
	}
	return nil
}

func pathIncludeSQL(alias string, patterns []string) (string, []any) {
	if len(patterns) == 0 {
		return "", nil
	}
	globs, args := indexdb.PathGlob(alias, patterns)
	return " AND (" + globs + ")", args
}

func pathIncludeNullSafeSQL(alias string, patterns []string) (string, []any) {
	if len(patterns) == 0 {
		return "", nil
	}
	globs, args := indexdb.PathGlob(alias, patterns)
	return " AND (" + alias + " IS NULL OR " + globs + ")", args
}

func pathExcludeSQL(alias string, patterns []string) (string, []any) {
	if len(patterns) == 0 {
		return "", nil
	}
	globs, args := indexdb.PathGlob(alias, patterns)
	return " AND (" + alias + " IS NULL OR NOT (" + globs + "))", args
}

func pathFilterSQL(alias string, include, exclude []string) (string, []any) {
	includeSQL, includeArgs := pathIncludeSQL(alias, include)
	excludeSQL, excludeArgs := pathExcludeSQL(alias, exclude)
	return includeSQL + excludeSQL, append(includeArgs, excludeArgs...)
}

func globMatch(pattern, s string) bool {
	patternRunes, pathRunes := []rune(pattern), []rune(s)
	patternIndex, pathIndex := 0, 0
	afterStar, starEnd := -1, 0

	for pathIndex < len(pathRunes) {
		switch {
		case patternIndex < len(patternRunes) && patternRunes[patternIndex] == '*':
			patternIndex++
			if patternIndex == len(patternRunes) {
				return true
			}
			afterStar, starEnd = patternIndex, pathIndex
		case patternIndex < len(patternRunes) && (patternRunes[patternIndex] == '?' || patternRunes[patternIndex] == pathRunes[pathIndex]):
			patternIndex++
			pathIndex++
		case afterStar >= 0:
			starEnd++
			patternIndex, pathIndex = afterStar, starEnd
		default:
			return false
		}
	}

	for patternIndex < len(patternRunes) && patternRunes[patternIndex] == '*' {
		patternIndex++
	}
	return patternIndex == len(patternRunes)
}

func pathMatchesFilters(path string, include, exclude []string) bool {
	path = vaultpath.Normalize(path).String()
	if len(include) > 0 {
		matched := false
		for _, pattern := range include {
			if globMatch(vaultpath.Normalize(pattern).String(), path) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, pattern := range exclude {
		if globMatch(vaultpath.Normalize(pattern).String(), path) {
			return false
		}
	}
	return true
}
