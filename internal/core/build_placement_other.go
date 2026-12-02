//go:build !darwin

package core

func existingBuildEntryName(string) string {
	return ""
}

func missingBuildNamesMatch(_, _, _ string) (bool, error) {
	return false, nil
}
