package indexdb

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const RollbackJournalSuffix = "-journal"

type BuildWriter struct {
	db          *sql.DB
	path        indexfs.Path
	destination indexfs.Path
	beforeOpen  func()
}

func StageBuild(destination indexfs.Path, copyPrevious bool, afterCopy, beforeOpen func()) (*BuildWriter, error) {
	path, err := reserveBuildDB(destination)
	if err != nil {
		return nil, err
	}
	access := sqliteCreate
	if copyPrevious {
		if err := copyBuildDB(destination.Disk(), path); err != nil {
			indexfs.Remove(path)
			return nil, err
		}
		afterCopy()
		access = sqliteReadWrite
	}
	db, err := openDBWithAccess(path.Disk(), access)
	if err != nil {
		indexfs.Remove(path)
		return nil, err
	}
	return &BuildWriter{db: db, path: path, destination: destination, beforeOpen: beforeOpen}, nil
}

func (w *BuildWriter) Path() disk.Path { return w.path.Disk() }

func (w *BuildWriter) Query(query string, args ...any) (*Rows, error) {
	return w.db.Query(query, args...)
}

func (w *BuildWriter) QueryRow(query string, args ...any) *Row {
	return w.db.QueryRow(query, args...)
}

func (w *BuildWriter) InitSchema(mode linkmodel.WikilinkMode) error { return InitSchema(w.db, mode) }

func (w *BuildWriter) Begin() (*BuildTx, error) {
	tx, err := w.db.Begin()
	if err != nil {
		return nil, err
	}
	return &BuildTx{writeTx{tx}}, nil
}

type BuildTx struct {
	writeTx
}

func (w *BuildWriter) CloseDatabase() error { return w.db.Close() }

func (w *BuildWriter) Discard() {
	w.db.Close()
	indexfs.Remove(w.path)
}

func (w *BuildWriter) Publish(destination indexfs.Path) error {
	if destination != w.destination {
		return fmt.Errorf("staged index destination changed from %s to %s", w.destination, destination)
	}
	return indexfs.Rename(w.path, w.destination)
}

func reserveBuildDB(dbp indexfs.Path) (indexfs.Path, error) {
	file, path, err := indexfs.CreateTemp(dbp.Parent(), disk.Base(dbp.Disk())+indexfs.TempSuffix+"*")
	if err != nil {
		return indexfs.Path{}, err
	}
	if err := file.Close(); err != nil {
		return indexfs.Path{}, errors.Join(err, indexfs.Remove(path))
	}
	return path, nil
}

func copyBuildDB(source disk.Path, destination indexfs.Path) error {
	in, err := disk.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := indexfs.OpenFile(destination, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func (w *BuildWriter) RecoverDestination() error {
	dbPath := w.destination.Disk()
	journalPath := disk.Append(dbPath, RollbackJournalSuffix)
	needsRecovery, err := RollbackJournalHasHeader(journalPath)
	if err != nil || !needsRecovery {
		return err
	}
	destination, err := disk.Lstat(dbPath)
	if err != nil {
		return err
	}
	if destination.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("cannot recover rollback journal %s for a symbolic link", journalPath)
	}
	db, err := openExistingIndex(dbPath, sqliteReadWrite, w.beforeOpen)
	if err != nil {
		return err
	}
	_, err = Version(db)
	err = ClassifyOpenError(dbPath, err)
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}
	needsRecovery, err = RollbackJournalHasHeader(journalPath)
	if err != nil {
		return err
	}
	if needsRecovery {
		return fmt.Errorf("rollback journal %s remains after recovery", journalPath)
	}
	return nil
}

func RollbackJournalHasHeader(path disk.Path) (bool, error) {
	info, err := disk.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("rollback journal %s is not a regular file", path)
	}
	if info.Size() == 0 {
		return false, nil
	}
	journal, err := disk.Open(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var first [1]byte
	_, err = journal.Read(first[:])
	if err == io.EOF {
		err = nil
	}
	return first[0] != 0, errors.Join(err, journal.Close())
}
