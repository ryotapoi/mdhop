package vaultfs

import "github.com/ryotapoi/mdhop/internal/disk/platform"

func moveEntry() error {
	return platform.RenameNoReplace("old", "new")
}
