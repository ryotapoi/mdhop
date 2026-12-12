//go:build !darwin

package disk

func ExistingEntryName(Path) string {
	return ""
}

func MissingNamesMatch(_ Path, _, _ string) (bool, error) {
	return false, nil
}

func NormalizesNewNames(_ Path) (bool, error) {
	return false, nil
}
