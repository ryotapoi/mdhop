//go:build !darwin

package disk

func DistinctLinkIDs(_, _ Path) bool {
	return false
}

func ExistingEntryName(Path) string {
	return ""
}

func MissingNamesMatch(_ Path, _, _ string) (bool, error) {
	return false, nil
}

func NormalizesNewNames(_ Path) (bool, error) {
	return false, nil
}
