package indexdb

import "github.com/ryotapoi/mdhop/internal/disk"

func CheckMigrationVersion(path disk.Path) error {
	return checkIndexBeforeRecovery(path, true)
}
