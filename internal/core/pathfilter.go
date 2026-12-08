package core

import (
	"fmt"
	"strings"
)

// validateGlobPatterns checks that none of the patterns use unsupported character classes.
func validateGlobPatterns(patterns []string) error {
	for _, p := range patterns {
		if strings.Contains(NormalizePath(p), "[") {
			return fmt.Errorf("unsupported glob pattern (character class): %s", p)
		}
	}
	return nil
}

// globOrSQL builds "alias GLOB ? OR alias GLOB ? ..." and its args.
func globOrSQL(alias string, patterns []string) (string, []any) {
	var parts []string
	var args []any
	for _, p := range patterns {
		parts = append(parts, alias+" GLOB ?")
		args = append(args, NormalizePath(p))
	}
	return strings.Join(parts, " OR "), args
}

// pathIncludeSQL generates a SQL fragment for path inclusion filtering.
// Returns ("", nil) for empty patterns.
func pathIncludeSQL(alias string, patterns []string) (string, []any) {
	if len(patterns) == 0 {
		return "", nil
	}
	globs, args := globOrSQL(alias, patterns)
	return " AND (" + globs + ")", args
}

// pathIncludeNullSafeSQL generates a SQL fragment for path inclusion filtering
// that keeps NULL-path nodes (phantom/tag), mirroring the NULL protection of
// PathExcludeSQL. Returns ("", nil) for empty patterns.
func pathIncludeNullSafeSQL(alias string, patterns []string) (string, []any) {
	if len(patterns) == 0 {
		return "", nil
	}
	globs, args := globOrSQL(alias, patterns)
	return " AND (" + alias + " IS NULL OR " + globs + ")", args
}

// globMatch implements SQLite GLOB semantics in Go.
// '*' matches any sequence of characters (including '/').
// '?' matches exactly one character.
// '[' is treated as a literal character (character classes not supported).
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
	path = NormalizePath(path)
	if len(include) > 0 {
		matched := false
		for _, pattern := range include {
			if globMatch(NormalizePath(pattern), path) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, pattern := range exclude {
		if globMatch(NormalizePath(pattern), path) {
			return false
		}
	}
	return true
}
