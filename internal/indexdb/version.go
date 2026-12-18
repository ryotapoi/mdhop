package indexdb

import (
	"errors"
	"fmt"
	"os"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

const InterpretationVersion = 31
const firstWikilinkModeVersion = 21

func Version(db Querier) (int, error) {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	if version > InterpretationVersion {
		return 0, fmt.Errorf("index version %d exceeds the supported version %d: %w", version, InterpretationVersion, ErrIndexTooNew)
	}
	return version, nil
}

func IsReadonlyRollback(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_READONLY_ROLLBACK
}

func indexRecoveryProbe(path disk.Path) (disk.Path, bool, error) {
	entry, err := disk.Lstat(path)
	if os.IsNotExist(err) {
		return disk.Path{}, false, nil
	}
	if err != nil {
		return disk.Path{}, false, err
	}
	if entry.Mode()&os.ModeSymlink != 0 {
		path, err = disk.EvalSymlinks(path)
		if os.IsNotExist(err) {
			return disk.Path{}, false, nil
		}
		if err != nil {
			return disk.Path{}, false, err
		}
		entry, err = disk.Stat(path)
		if err != nil {
			return disk.Path{}, false, err
		}
	}
	if !entry.Mode().IsRegular() {
		return disk.Path{}, false, nil
	}
	walMode, err := usesWALJournal(path)
	return path, walMode, err
}

func checkIndexBeforeRecovery(path disk.Path, checkWithoutSidecars bool) error {
	path, walMode, err := indexRecoveryProbe(path)
	if err != nil || path == (disk.Path{}) {
		return err
	}
	if walMode {
		return checkSnapshotIndexVersion(path, disk.Append(path, "-wal"), false)
	}
	journal := disk.Append(path, RollbackJournalSuffix)
	mayNeedRollback, err := RollbackJournalHasHeader(journal)
	if err != nil || (!mayNeedRollback && !checkWithoutSidecars) {
		return err
	}
	probe, err := openDBWithAccess(path, sqliteReadOnly)
	if err != nil {
		return err
	}
	_, versionErr := Version(probe)
	if err := probe.Close(); err != nil {
		return errors.Join(versionErr, err)
	}
	if !IsReadonlyRollback(versionErr) {
		if errors.Is(versionErr, ErrIndexTooNew) || isSQLiteBusy(versionErr) {
			return versionErr
		}
		return nil
	}
	isSQLite, err := hasSQLiteHeader(path)
	if err != nil || !isSQLite {
		return err
	}
	return checkSnapshotIndexVersion(path, journal, true)
}

func checkSnapshotIndexVersion(path, sidecar disk.Path, requireSidecar bool) error {
	staged, err := stageRecoverySnapshot(path, sidecar, requireSidecar)
	if err != nil {
		return err
	}
	defer indexfs.RemoveAll(staged.Parent())
	copyDB, err := openDBWithAccess(staged.Disk(), sqliteReadWrite)
	if err != nil {
		return err
	}
	_, versionErr := Version(copyDB)
	if IsDamagedIndex(versionErr) {
		versionErr = nil
	}
	return errors.Join(versionErr, copyDB.Close())
}
