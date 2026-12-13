package indexdb

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func ProbeReadMode(path disk.Path) (linkmodel.WikilinkMode, error) {
	return probeWikilinkMode(path, true, false, nil)
}

func ProbeBuildMode(path disk.Path, protectTarget, full bool, override *linkmodel.WikilinkMode) (linkmodel.WikilinkMode, error) {
	return probeWikilinkMode(path, protectTarget, full, override)
}

func WikilinkModeAtVersion(db Querier, version int) (linkmodel.WikilinkMode, error) {
	if version < firstWikilinkModeVersion {
		return linkmodel.WikilinkStrict, nil
	}
	var value string
	if err := db.QueryRow("SELECT wikilink_mode FROM index_settings WHERE id=1").Scan(&value); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("index wikilink mode is missing; rebuild the index with an explicit mode")
		}
		return "", err
	}
	return linkmodel.ParseWikilinkMode(value)
}

type VersionCheckError struct{ error }

func (e VersionCheckError) Unwrap() error { return e.error }

func probeWikilinkMode(path disk.Path, readOnly, allowDamaged bool, override *linkmodel.WikilinkMode) (linkmodel.WikilinkMode, error) {
	info, err := disk.Stat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		if readOnly && allowDamaged && override != nil {
			return *override, nil
		}
		return "", fmt.Errorf("index is not a regular file: %s", path)
	}
	versionOnly := readOnly && override != nil
	if err := checkIndexBeforeRecovery(path, versionOnly); err != nil {
		err = ClassifyOpenError(path, err)
		if errors.Is(err, ErrIndexNotFound) {
			return "", nil
		}
		return "", VersionCheckError{err}
	}
	if versionOnly {
		return *override, nil
	}
	db, err := openDBWithAccess(path, existingSQLiteAccess(readOnly))
	if err != nil {
		return "", err
	}
	defer db.Close()
	version, err := Version(db)
	if err != nil {
		err = ClassifyOpenError(path, err)
		if errors.Is(err, ErrIndexNotFound) {
			return "", nil
		}
		if allowDamaged && IsDamagedIndex(err) {
			return linkmodel.WikilinkStrict, nil
		}
		if allowDamaged && readOnly && IsReadonlyRollback(err) {
			return ModeOfUnreadableSymlinkTarget(path, err)
		}
		return "", err
	}
	if override != nil {
		return *override, nil
	}
	return WikilinkModeAtVersion(db, version)
}

func IsDamagedIndex(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	code := sqliteErr.Code() & 0xff
	return code == sqlite3.SQLITE_NOTADB || code == sqlite3.SQLITE_CORRUPT
}

func ModeOfUnreadableSymlinkTarget(path disk.Path, cause error) (linkmodel.WikilinkMode, error) {
	isSQLite, err := hasSQLiteHeader(path)
	if err != nil {
		return "", err
	}
	if !isSQLite {
		return linkmodel.WikilinkStrict, nil
	}
	return "", cause
}

func hasSQLiteHeader(path disk.Path) (bool, error) {
	file, err := disk.Open(path)
	if err != nil {
		return false, err
	}
	const magic = "SQLite format 3\x00"
	var header [len(magic)]byte
	_, err = io.ReadFull(file, header[:])
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return false, err
	}
	return string(header[:]) == magic, nil
}

func WikilinkMode(db Querier) (linkmodel.WikilinkMode, error) {
	version, err := Version(db)
	if err != nil {
		return "", err
	}
	return WikilinkModeAtVersion(db, version)
}
