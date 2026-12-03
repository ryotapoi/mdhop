//go:build !darwin

package core

import "github.com/ryotapoi/mdhop/internal/disk"

func existingBuildEntryName(disk.Path) string {
	return ""
}

func missingBuildNamesMatch(_ disk.Path, _, _ string) (bool, error) {
	return false, nil
}
