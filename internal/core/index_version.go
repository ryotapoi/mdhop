package core

import (
	"errors"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func indexVersion(db dbExecer) (int, error) {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	if version > indexInterpretationVersion {
		return 0, fmt.Errorf("index version %d exceeds the supported version %d: %w", version, indexInterpretationVersion, ErrIndexTooNew)
	}
	return version, nil
}

func isSQLiteReadonlyRollback(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_READONLY_ROLLBACK
}

func checkIndexBeforeRecovery(path disk.Path, checkWithoutSidecars bool) error {
	entry, err := disk.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if entry.Mode()&os.ModeSymlink != 0 {
		path, err = disk.EvalSymlinks(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		entry, err = disk.Stat(path)
		if err != nil {
			return err
		}
	}
	if !entry.Mode().IsRegular() {
		return nil
	}
	walMode, err := usesWALJournal(path)
	if err != nil {
		return err
	}
	if walMode {
		return checkSnapshotIndexVersion(path, path+"-wal", false)
	}
	journal := path + rollbackJournalSuffix
	mayNeedRollback, err := rollbackJournalHasHeader(journal)
	if err != nil || (!mayNeedRollback && !checkWithoutSidecars) {
		return err
	}
	probe, err := openDBWithAccess(path, sqliteReadOnly)
	if err != nil {
		return err
	}
	_, versionErr := indexVersion(probe)
	if err := probe.Close(); err != nil {
		return errors.Join(versionErr, err)
	}
	if !isSQLiteReadonlyRollback(versionErr) {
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
	// SQLite can modify a rollback journal or WAL shared memory while opening
	// an index. Read the committed version from a private copy instead.
	dir, err := indexfs.MkdirTemp(indexTemporaryRoot(), "mdhop-index-version-*")
	if err != nil {
		return err
	}
	defer indexfs.RemoveAll(dir)
	if err := copyIndexSnapshotFiles(dir, []disk.Path{path, sidecar}); err != nil {
		return err
	}
	if requireSidecar {
		if _, err := disk.Stat(dir.Child(disk.Base(sidecar)).Disk()); err != nil {
			return err
		}
	}
	copyDB, err := openStagedIndex(dir.Child(disk.Base(path)))
	if err != nil {
		return err
	}
	_, versionErr := indexVersion(copyDB)
	if isDamagedSQLiteIndex(versionErr) {
		versionErr = nil
	}
	return errors.Join(versionErr, copyDB.Close())
}
