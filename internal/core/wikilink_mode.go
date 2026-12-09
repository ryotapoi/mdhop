package core

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type WikilinkMode string

const (
	WikilinkStrict  WikilinkMode = "strict"
	WikilinkNearest WikilinkMode = "nearest"
	WikilinkOff     WikilinkMode = "off"

	defaultWikilinkMode = WikilinkNearest
)

func ParseWikilinkMode(value string) (WikilinkMode, error) {
	mode := WikilinkMode(value)
	switch mode {
	case WikilinkStrict, WikilinkNearest, WikilinkOff:
		return mode, nil
	default:
		return "", diagnostic.Errorf("invalid wikilink mode %q (must be strict, nearest, or off)", value)
	}
}

func (mode WikilinkMode) recognizesWikilinks() bool {
	return mode != WikilinkOff
}

func (mode WikilinkMode) usesNearestBasename() bool {
	return mode == WikilinkNearest || mode == WikilinkOff
}

func indexWikilinkMode(db dbExecer, version int) (WikilinkMode, error) {
	if version < firstWikilinkModeVersion {
		return WikilinkStrict, nil
	}
	var value string
	if err := db.QueryRow("SELECT wikilink_mode FROM index_settings WHERE id=1").Scan(&value); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("index wikilink mode is missing; rebuild the index with an explicit mode")
		}
		return "", err
	}
	return ParseWikilinkMode(value)
}

type indexVersionCheckError struct{ error }

func (e indexVersionCheckError) Unwrap() error { return e.error }

// A missing index returns an empty mode.
func probeWikilinkMode(path disk.Path, readOnly, allowDamaged bool, override *WikilinkMode) (WikilinkMode, error) {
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
		err = classifyIndexOpenError(path, err)
		if errors.Is(err, ErrIndexNotFound) {
			return "", nil
		}
		return "", indexVersionCheckError{err}
	}
	if versionOnly {
		return *override, nil
	}
	db, err := openDBWithAccess(path, existingSQLiteAccess(readOnly))
	if err != nil {
		return "", err
	}
	defer db.Close()
	version, err := indexVersion(db)
	if err != nil {
		err = classifyIndexOpenError(path, err)
		if errors.Is(err, ErrIndexNotFound) {
			return "", nil
		}
		if allowDamaged && isDamagedSQLiteIndex(err) {
			return WikilinkStrict, nil
		}
		if allowDamaged && readOnly && isSQLiteReadonlyRollback(err) {
			// A non-index symlink target may have a stale journal. A full
			// build can replace the symlink without touching its target.
			return modeOfUnreadableSymlinkTarget(path, err)
		}
		return "", err
	}
	if override != nil {
		return *override, nil
	}
	return indexWikilinkMode(db, version)
}

func isDamagedSQLiteIndex(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	code := sqliteErr.Code() & 0xff
	return code == sqlite3.SQLITE_NOTADB || code == sqlite3.SQLITE_CORRUPT
}

func modeOfUnreadableSymlinkTarget(path disk.Path, cause error) (WikilinkMode, error) {
	isSQLite, err := hasSQLiteHeader(path)
	if err != nil {
		return "", err
	}
	if !isSQLite {
		return WikilinkStrict, nil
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

func wikilinkModeFromIndex(db dbExecer) (WikilinkMode, error) {
	version, err := indexVersion(db)
	if err != nil {
		return "", err
	}
	return indexWikilinkMode(db, version)
}

type buildWikilinkMode struct {
	explicit *WikilinkMode
	legacy   disk.Path
	full     bool
}

func (selection buildWikilinkMode) selectMode(config *WikilinkMode, destination disk.Path) (WikilinkMode, error) {
	override := selection.explicit
	if override == nil {
		override = config
	}
	if selection.legacy != "" {
		mode, err := probeWikilinkMode(selection.legacy, false, true, nil)
		if err != nil {
			return "", err
		}
		if mode != "" {
			override = &mode
		}
	}
	readOnly := false
	if selection.full {
		info, err := disk.Lstat(destination)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		readOnly = info != nil && info.Mode()&os.ModeSymlink != 0
	}
	mode, err := probeWikilinkMode(destination, readOnly, selection.full, override)
	if err != nil {
		return "", err
	}
	if override != nil {
		return *override, nil
	}
	if mode == "" {
		return defaultWikilinkMode, nil
	}
	return mode, nil
}
