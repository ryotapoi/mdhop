package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
	"modernc.org/sqlite"
)

// PlanAdd prepares notes for addition without changing the vault or index.
func PlanAdd(vaultPath string, opts AddOptions, locations ...Locations) (*AddResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanAdd(opts)
}

// PlanAdd uses the configuration selected for this command.
func (v ConfiguredVault) PlanAdd(opts AddOptions) (*AddResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	record, err := readMutationRecord(indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	if record != nil {
		return nil, record
	}
	db, err := copyAddIndex(vaultPath, indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := checkIndex(db, ""); err != nil {
		return nil, err
	}

	plan, err := prepareAdd(db, vaultPath, opts, indexFiles, v.loadConfig)
	if err != nil {
		return nil, err
	}
	if err := validateMutationRewrites(vaultPath, plan.rewrites); err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	oldLinks, err := readBasenameLinks(tx)
	if err != nil {
		return nil, err
	}
	signatures := make(map[int64]fileSignature, len(plan.rewrites))
	for _, rewrite := range plan.rewrites {
		signature := signatureOf(rewrite.info)
		signature.size = int64(len(rewrite.content))
		signatures[*rewrite.sourceID] = signature
	}
	if err := plan.writeIndex(tx, signatures); err != nil {
		return nil, err
	}
	nextLinks, err := readBasenameLinks(tx)
	if err != nil {
		return nil, err
	}
	plan.result.Retargeted = retargetedLinks(oldLinks, nextLinks, nil)
	if plan.result.Retargeted == nil {
		plan.result.Retargeted = []RetargetedLink{}
	}
	return &plan.result, nil
}

func copyAddIndex(vaultPath string, path disk.Path) (_ *sql.DB, openErr error) {
	if err := requireExistingIndex(path); err != nil {
		return nil, err
	}
	defer func() { openErr = classifyIndexOpenError(path, openErr) }()
	canonical, err := disk.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	walMode, err := usesWALJournal(canonical)
	if err != nil {
		return nil, err
	}
	journalPath := canonical + rollbackJournalSuffix
	needsRollback, err := rollbackJournalHasHeader(journalPath)
	if err != nil {
		return nil, err
	}
	files := []disk.Path{canonical}
	if walMode {
		files = append(files, canonical+"-wal")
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
		defer disk.RemoveAll(disk.Dir(staging))
		sourcePath = staging
	}
	source, err := indexSQLiteURI(sourcePath, existingSQLiteAccess(!needsRollback))
	if err != nil {
		return nil, err
	}
	if sourcePath == canonical {
		source += "&readonly_shm=1"
	}
	db, err := sql.Open("sqlite", "file::memory:?cache=private&_pragma=temp_store(memory)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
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

func stageAddSnapshot(vaultPath string, selected disk.Path, paths []disk.Path) (_ disk.Path, stageErr error) {
	// SQLite can create WAL shared memory or recover a journal beside the copy.
	dbPath := paths[0]
	dir, err := makeAddSnapshotDir(disk.Path(vaultPath), disk.Dir(dbPath), disk.Dir(selected))
	if err != nil {
		return "", err
	}
	defer func() {
		if stageErr != nil {
			disk.RemoveAll(dir)
		}
	}()
	if err := copyIndexSnapshotFiles(dir, paths); err != nil {
		return "", err
	}
	return disk.Join(dir, disk.Base(dbPath)), nil
}

func makeAddSnapshotDir(protectedPaths ...disk.Path) (disk.Path, error) {
	protected := make([]os.FileInfo, 0, len(protectedPaths))
	for _, path := range protectedPaths {
		info, err := disk.Stat(path)
		if err != nil {
			return "", err
		}
		protected = append(protected, info)
	}

	var createErr error
	for _, candidate := range []disk.Path{disk.Path(os.TempDir()), "/tmp", "/var/tmp"} {
		absolute, err := disk.Abs(candidate)
		if err != nil {
			createErr = err
			continue
		}
		dir, err := disk.EvalSymlinks(absolute)
		if err != nil {
			createErr = err
			continue
		}
		inside, err := addSnapshotInsideProtectedDir(dir, protected)
		if err != nil {
			createErr = err
			continue
		}
		if inside {
			continue
		}
		staging, err := disk.MkdirTemp(dir, "mdhop-add-index-*")
		if err == nil {
			return staging, nil
		}
		createErr = err
	}
	if createErr != nil {
		return "", createErr
	}
	return "", errors.New("no temporary directory outside the vault and index directory")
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
