package core

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"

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
		return "", fmt.Errorf("invalid wikilink mode %q (must be strict, nearest, or off)", value)
	}
}

func (mode WikilinkMode) recognizesWikilinks() bool {
	return mode != WikilinkOff
}

func (mode WikilinkMode) usesNearestBasename() bool {
	return mode == WikilinkNearest || mode == WikilinkOff
}

func indexVersion(db dbExecer) (int, error) {
	var version int
	err := db.QueryRow("PRAGMA user_version").Scan(&version)
	return version, err
}

func indexWikilinkMode(db dbExecer, version int) (WikilinkMode, error) {
	if version != indexInterpretationVersion {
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

// A missing file returns an empty mode. An old index predates the mode column.
func probeWikilinkMode(path disk.Path, readOnly, allowDamaged bool) (WikilinkMode, error) {
	info, err := disk.Stat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("index is not a regular file: %s", path)
	}
	db, err := openDBWithAccess(path, readOnly)
	if err != nil {
		return "", err
	}
	defer db.Close()
	version, err := indexVersion(db)
	if err != nil {
		if allowDamaged && isDamagedSQLiteIndex(err) {
			return WikilinkStrict, nil
		}
		var sqliteErr *sqlite.Error
		if allowDamaged && readOnly && errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_READONLY_ROLLBACK {
			// A non-index symlink target may have a stale journal. A full
			// build can replace the symlink without touching its target.
			return modeOfUnreadableSymlinkTarget(path, err)
		}
		return "", err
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
	file, err := disk.Open(path)
	if err != nil {
		return "", err
	}
	const magic = "SQLite format 3\x00"
	var header [len(magic)]byte
	_, err = io.ReadFull(file, header[:])
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if string(header[:]) != magic {
		return WikilinkStrict, nil
	}
	return "", cause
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
	if selection.legacy != "" {
		mode, err := probeWikilinkMode(selection.legacy, false, true)
		if err != nil || mode != "" {
			return mode, err
		}
	}
	if selection.explicit != nil {
		return *selection.explicit, nil
	}
	if config != nil {
		return *config, nil
	}
	readOnly := false
	if selection.full {
		info, err := disk.Lstat(destination)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		readOnly = info != nil && info.Mode()&os.ModeSymlink != 0
	}
	mode, err := probeWikilinkMode(destination, readOnly, selection.full)
	if mode == "" && err == nil {
		mode = defaultWikilinkMode
	}
	return mode, err
}
