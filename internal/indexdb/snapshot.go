package indexdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"modernc.org/sqlite"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

func copyIndexSnapshotFiles(dir indexfs.Path, paths []disk.Path) error {
	original := make([]os.FileInfo, len(paths))
	for i, path := range paths {
		info, err := disk.Stat(path)
		if i != 0 && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		original[i] = info
	}

	for i, path := range paths {
		if original[i] == nil {
			continue
		}
		if err := copyIndexSnapshotFile(path, dir.Child(disk.Base(path))); err != nil {
			return err
		}
	}
	for i, path := range paths {
		info, err := disk.Stat(path)
		if original[i] == nil && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if original[i] == nil || !os.SameFile(original[i], info) || original[i].Size() != info.Size() || original[i].ModTime().UnixNano() != info.ModTime().UnixNano() {
			return fmt.Errorf("index changed while copying %s", path)
		}
	}
	return nil
}

func copyIndexSnapshotFile(source disk.Path, destination indexfs.Path) error {
	in, err := disk.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := indexfs.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func stageRecoverySnapshot(path, sidecar disk.Path, requireSidecar bool) (_ indexfs.Path, stageErr error) {
	dir, err := indexfs.MkdirTemp(indexTemporaryRoot(), "mdhop-index-version-*")
	if err != nil {
		return indexfs.Path{}, err
	}
	defer func() {
		if stageErr != nil {
			indexfs.RemoveAll(dir)
		}
	}()
	if err := copyIndexSnapshotFiles(dir, []disk.Path{path, sidecar}); err != nil {
		return indexfs.Path{}, err
	}
	if requireSidecar {
		if _, err := disk.Stat(dir.Child(disk.Base(sidecar)).Disk()); err != nil {
			return indexfs.Path{}, err
		}
	}
	return dir.Child(disk.Base(path)), nil
}

func restoreRollbackSnapshot(path disk.Path) (*sql.DB, error) {
	canonical, err := disk.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	staged, err := stageRecoverySnapshot(canonical, disk.Append(canonical, RollbackJournalSuffix), true)
	if err != nil {
		return nil, err
	}
	defer indexfs.RemoveAll(staged.Parent())
	source, err := indexSQLiteURI(staged.Disk(), sqliteReadWrite)
	if err != nil {
		return nil, err
	}
	return restoreIndexSnapshot(source)
}

func CopyForAdd(vaultPath, path disk.Path) (_ *AddPreview, openErr error) {
	if err := requireExistingIndex(path); err != nil {
		return nil, err
	}
	defer func() { openErr = ClassifyOpenError(path, openErr) }()
	canonical, err := disk.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	walMode, err := usesWALJournal(canonical)
	if err != nil {
		return nil, err
	}
	journalPath := disk.Append(canonical, RollbackJournalSuffix)
	needsRollback, err := RollbackJournalHasHeader(journalPath)
	if err != nil {
		return nil, err
	}
	files := []disk.Path{canonical}
	if walMode {
		files = append(files, disk.Append(canonical, "-wal"))
	}
	if needsRollback {
		files = append(files, journalPath)
	}

	sourcePath := canonical
	if len(files) > 1 {
		staging, err := stageAddSnapshot(vaultPath, path, files)
		if err != nil {
			return nil, err
		}
		defer indexfs.RemoveAll(staging.Parent())
		sourcePath = staging.Disk()
	}
	source, err := indexSQLiteURI(sourcePath, existingSQLiteAccess(!needsRollback))
	if err != nil {
		return nil, err
	}
	if sourcePath == canonical {
		source += "&readonly_shm=1"
	}
	db, err := restoreIndexSnapshot(source)
	if err != nil {
		return nil, err
	}
	preview := &AddPreview{db: db}
	if _, err := checkIndex(preview, disk.Path{}); err != nil {
		db.Close()
		return nil, err
	}
	return preview, nil
}

func restoreIndexSnapshot(source string) (*sql.DB, error) {
	db, err := openSQLite("file::memory:?cache=private&_pragma=temp_store(memory)")
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	err = conn.Raw(func(driverConn any) error {
		backup, err := driverConn.(interface {
			NewRestore(string) (*sqlite.Backup, error)
		}).NewRestore(source)
		if err != nil {
			return err
		}
		_, err = backup.Step(-1)
		return errors.Join(err, backup.Finish())
	})
	conn.Close()
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read index snapshot: %w", err)
	}
	return db, nil
}

func usesWALJournal(path disk.Path) (bool, error) {
	file, err := disk.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	const writeVersionOffset, walModeVersion = 18, 2
	var version [1]byte
	if _, err := file.ReadAt(version[:], writeVersionOffset); err != nil {
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err
	}
	return version[0] == walModeVersion, nil
}

func stageAddSnapshot(vaultPath, selected disk.Path, paths []disk.Path) (_ indexfs.Path, stageErr error) {
	dbPath := paths[0]
	dir, err := makeAddSnapshotDir(vaultPath, disk.Dir(dbPath), disk.Dir(selected))
	if err != nil {
		return indexfs.Path{}, err
	}
	defer func() {
		if stageErr != nil {
			indexfs.RemoveAll(dir)
		}
	}()
	if err := copyIndexSnapshotFiles(dir, paths); err != nil {
		return indexfs.Path{}, err
	}
	return dir.Child(disk.Base(dbPath)), nil
}

func makeAddSnapshotDir(protectedPaths ...disk.Path) (indexfs.Path, error) {
	protected := make([]os.FileInfo, 0, len(protectedPaths))
	for _, path := range protectedPaths {
		info, err := disk.Stat(path)
		if err != nil {
			return indexfs.Path{}, err
		}
		protected = append(protected, info)
	}

	var createErr error
	for _, candidate := range addSnapshotRoots() {
		dir, err := candidate.CanonicalDirectory()
		if err != nil {
			createErr = err
			continue
		}
		inside, err := addSnapshotInsideProtectedDir(dir.Disk(), protected)
		if err != nil {
			createErr = err
			continue
		}
		if inside {
			continue
		}
		staging, err := indexfs.MkdirTemp(dir, "mdhop-add-index-*")
		if err == nil {
			return staging, nil
		}
		createErr = err
	}
	if createErr != nil {
		return indexfs.Path{}, createErr
	}
	return indexfs.Path{}, errors.New("no temporary directory outside the vault and index directory")
}

func addSnapshotInsideProtectedDir(dir disk.Path, protected []os.FileInfo) (bool, error) {
	for {
		info, err := disk.Stat(dir)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(protected, func(root os.FileInfo) bool { return os.SameFile(info, root) }) {
			return true, nil
		}
		parent := disk.Dir(dir)
		if parent == dir {
			return false, nil
		}
		dir = parent
	}
}

type AddPreview struct {
	db *sql.DB
}

func (p *AddPreview) Query(query string, args ...any) (*Rows, error) {
	return p.db.Query(query, args...)
}

func (p *AddPreview) QueryRow(query string, args ...any) *Row {
	return p.db.QueryRow(query, args...)
}

func (p *AddPreview) Close() error { return p.db.Close() }

func (p *AddPreview) Begin() (*MutationTx, error) {
	return beginMutation(p.db)
}

func indexTemporaryRoot() indexfs.Path { return indexfs.FromLocation(disk.FromOS(os.TempDir())) }

func addSnapshotRoots() []indexfs.Path {
	return []indexfs.Path{indexTemporaryRoot(), indexfs.FromLocation(disk.FromOS("/tmp")), indexfs.FromLocation(disk.FromOS("/var/tmp"))}
}
