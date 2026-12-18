package indexdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type Row = sql.Row
type Rows = sql.Rows
type Result = sql.Result
type NullInt64 = sql.NullInt64
type NullString = sql.NullString

var ErrNoRows = sql.ErrNoRows

type Querier interface {
	Query(query string, args ...any) (*Rows, error)
	QueryRow(query string, args ...any) *Row
}

type Writer interface {
	Querier
	Exec(query string, args ...any) (Result, error)
}

type Reader struct {
	db *sql.DB
	tx *sql.Tx
}

func (r *Reader) Query(query string, args ...any) (*Rows, error) {
	return r.tx.Query(query, args...)
}

func (r *Reader) QueryRow(query string, args ...any) *Row {
	return r.tx.QueryRow(query, args...)
}

func (r *Reader) Close() {
	r.tx.Rollback()
	r.db.Close()
}

func OpenRead(path disk.Path, beforeOpen func()) (*Reader, error) {
	if err := requireExistingIndex(path); err != nil {
		return nil, err
	}
	canonical, walMode, err := indexRecoveryProbe(path)
	if err != nil {
		return nil, ClassifyOpenError(path, err)
	}
	switch {
	case walMode:
		err = checkSnapshotIndexVersion(canonical, disk.Append(canonical, "-wal"), false)
	case canonical != (disk.Path{}):
		_, err = RollbackJournalHasHeader(disk.Append(canonical, RollbackJournalSuffix))
	}
	if err != nil {
		return nil, ClassifyOpenError(path, err)
	}
	if beforeOpen != nil {
		beforeOpen()
	}
	db, err := openDBWithAccess(path, sqliteReadOnly)
	if err != nil {
		return nil, err
	}
	reader, err := validatedReader(db, path)
	if !IsReadonlyRollback(err) {
		return reader, err
	}
	db, err = restoreRollbackSnapshot(path)
	if err != nil {
		return nil, ClassifyOpenError(path, err)
	}
	return validatedReader(db, path)
}

func validatedReader(db *sql.DB, path disk.Path) (*Reader, error) {
	r, err := beginRead(db, path)
	if err != nil {
		return nil, err
	}
	if _, err := checkIndex(r, path); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func OpenBuildInput(path disk.Path) (*Reader, error) {
	db, err := openExistingIndex(path, sqliteReadOnly, nil)
	if err != nil {
		return nil, err
	}
	return beginRead(db, path)
}

func beginRead(db *sql.DB, path disk.Path) (*Reader, error) {
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		db.Close()
		return nil, ClassifyOpenError(path, err)
	}
	return &Reader{db: db, tx: tx}, nil
}

func openExistingIndex(path disk.Path, access sqliteAccess, beforeOpen func()) (*sql.DB, error) {
	if err := requireExistingIndex(path); err != nil {
		return nil, err
	}
	if err := checkIndexBeforeRecovery(path, false); err != nil {
		return nil, ClassifyOpenError(path, err)
	}
	if beforeOpen != nil {
		beforeOpen()
	}
	return openDBWithAccess(path, access)
}

type MutationWriter struct {
	db *sql.DB
}

func OpenMutation(path indexfs.Path, beforeOpen func()) (*MutationWriter, error) {
	db, err := openExistingIndex(path.Disk(), sqliteReadWrite, beforeOpen)
	if err != nil {
		return nil, err
	}
	if _, err := checkIndex(db, path.Disk()); err != nil {
		db.Close()
		return nil, err
	}
	return &MutationWriter{db: db}, nil
}

func (w *MutationWriter) Query(query string, args ...any) (*Rows, error) {
	return w.db.Query(query, args...)
}

func (w *MutationWriter) QueryRow(query string, args ...any) *Row {
	return w.db.QueryRow(query, args...)
}

func (w *MutationWriter) Close() error { return w.db.Close() }

func (w *MutationWriter) Begin() (*MutationTx, error) {
	return beginMutation(w.db)
}

type MutationTx struct {
	writeTx
}

func beginMutation(db *sql.DB) (*MutationTx, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	return &MutationTx{writeTx{tx}}, nil
}

type writeTx struct {
	tx *sql.Tx
}

func (w writeTx) Query(query string, args ...any) (*Rows, error) {
	return w.tx.Query(query, args...)
}

func (w writeTx) QueryRow(query string, args ...any) *Row {
	return w.tx.QueryRow(query, args...)
}

func (w writeTx) Exec(query string, args ...any) (Result, error) {
	return w.tx.Exec(query, args...)
}

func (w writeTx) Rollback() error { return w.tx.Rollback() }

func (w writeTx) Commit() error { return w.tx.Commit() }

var (
	ErrIndexNotFound        = errors.New("index not found")
	ErrIndexRequiresRebuild = errors.New("index requires rebuild")
	ErrIndexTooNew          = errors.New("use a newer version of mdhop")
)

type sqliteAccess string

const (
	sqliteCreate    sqliteAccess = "rwc"
	sqliteReadWrite sqliteAccess = "rw"
	sqliteReadOnly  sqliteAccess = "ro"
)

func existingSQLiteAccess(readOnly bool) sqliteAccess {
	if readOnly {
		return sqliteReadOnly
	}
	return sqliteReadWrite
}

func openDBWithAccess(path disk.Path, access sqliteAccess) (*sql.DB, error) {
	uri, err := indexSQLiteURI(path, access)
	if err != nil {
		return nil, err
	}
	return openSQLite(uri)
}

func openSQLite(uri string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func indexSQLiteURI(path disk.Path, access sqliteAccess) (string, error) {
	absolute, err := disk.Abs(path)
	if err != nil {
		return "", err
	}
	params := url.Values{"_pragma": {"busy_timeout(5000)"}, "mode": {string(access)}}
	uri := url.URL{Scheme: "file", Path: absolute.String(), RawQuery: params.Encode()}
	return uri.String(), nil
}

func requireExistingIndex(dbp disk.Path) error {
	if _, err := disk.Stat(dbp); errors.Is(err, os.ErrNotExist) {
		return indexRebuildError{fmt.Errorf("%w: run 'mdhop build' first", ErrIndexNotFound)}
	}
	return nil
}

func ClassifyOpenError(path disk.Path, err error) error {
	var sqliteErr *sqlite.Error
	if errors.Is(err, os.ErrNotExist) ||
		(errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CANTOPEN) {
		if missing := requireExistingIndex(path); missing != nil {
			return missing
		}
	}
	return err
}

func checkIndex(db Querier, dbPath disk.Path) (linkmodel.WikilinkMode, error) {
	const interpretationMessage = "index interpretation requires rebuild: run 'mdhop build' first"
	version, err := Version(db)
	if err != nil {
		if dbPath != (disk.Path{}) {
			err = ClassifyOpenError(dbPath, err)
		}
		if isSQLiteBusy(err) || IsReadonlyRollback(err) || errors.Is(err, ErrIndexTooNew) || errors.Is(err, ErrIndexNotFound) {
			return "", err
		}
		return "", errors.New(interpretationMessage)
	}
	if version != InterpretationVersion {
		return "", indexRebuildError{errors.New(interpretationMessage)}
	}
	err = CheckSchema(db)
	if err != nil && !isSQLiteBusy(err) {
		return "", fmt.Errorf("index schema requires rebuild: run 'mdhop build' first: %w", err)
	}
	if err != nil {
		return "", err
	}
	return WikilinkModeAtVersion(db, version)
}

func CheckSchema(db Querier) error {
	rows, err := db.Query("SELECT reference_target, in_table, wiki_syntax, mtime_ns, size FROM edges, nodes LIMIT 0")
	if err == nil {
		err = rows.Close()
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_ERROR {
		return indexRebuildError{err}
	}
	return err
}

func isSQLiteBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

type indexRebuildError struct{ error }

func (e indexRebuildError) Is(target error) bool {
	return target == ErrIndexRequiresRebuild
}

func (e indexRebuildError) Unwrap() error { return e.error }

func IsSQLError(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_ERROR
}
