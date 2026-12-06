//go:build !darwin

package core

import "github.com/ryotapoi/mdhop/internal/disk"

func existingBuildEntryName(disk.Path) string {
	return ""
}

func missingDiskNamesMatch(_ disk.Path, _, _ string) (bool, error) {
	return false, nil
}

func diskNormalizesNewNames(_ disk.Path) (bool, error) {
	return false, nil
}
