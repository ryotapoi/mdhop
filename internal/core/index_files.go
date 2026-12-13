package core

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const mutationRecordSuffix = mutation.RecordSuffix

const indexTempSuffix = indexfs.TempSuffix
const rollbackJournalSuffix = indexdb.RollbackJournalSuffix

var sqliteSidecarSuffixes = [...]string{rollbackJournalSuffix, "-wal", "-shm"}

type indexFileNames struct {
	dbNames        []string
	files          []string
	prefixes       []string
	temporaryFiles map[string]bool
}

func reservedIndexNames(dbPath disk.Path, defaultIndex bool) indexFileNames {
	index := disk.Base(dbPath)
	record := index + mutationRecordSuffix
	names := indexFileNames{
		dbNames:  []string{index},
		files:    []string{index + indexLockSuffix},
		prefixes: []string{index + indexTempSuffix, record + indexTempSuffix},
	}
	for _, suffix := range sqliteSidecarSuffixes {
		names.files = append(names.files, index+suffix)
	}
	names.files = append(names.files, record)
	if defaultIndex {
		names.files = append(names.files, cacheOriginName)
		names.prefixes = append(names.prefixes, cacheOriginName+indexTempSuffix)
	}
	return names
}

func (n indexFileNames) contains(name string) bool {
	if n.temporaryFiles[name] || slices.Contains(n.dbNames, name) || slices.Contains(n.files, name) {
		return true
	}
	for _, prefix := range n.prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

type indexFileMatcher struct {
	dbPath     indexfs.Path
	lockPath   indexfs.Path
	parent     disk.Path
	parentInfo os.FileInfo
	names      indexFileNames
	parents    map[disk.Path]bool
}

func resolveIndexFiles(vaultPath string, locations ...Locations) (*indexFileMatcher, error) {
	path, err := resolveIndexPath(vaultPath, selectedLocations(locations))
	if err != nil {
		return nil, err
	}
	return newIndexFileMatcher(path, selectedLocations(locations).DBPath == "")
}

func newIndexFileMatcher(dbPath indexfs.Path, defaultIndex bool) (*indexFileMatcher, error) {
	parent, base := disk.Dir(dbPath.Disk()), disk.Base(dbPath.Disk())
	parentInfo, err := disk.Stat(parent)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	entries, err := disk.ReadDir(parent)
	if err != nil && !os.IsNotExist(err) && !errors.Is(err, os.ErrPermission) {
		return nil, err
	}

	directory := directoryEntries{parent: parent, entries: entries}
	indexNames, err := directory.names(base)
	if err != nil {
		return nil, err
	}
	if len(indexNames) == 1 {
		base = indexNames[0]
	}
	dbPath = dbPath.Parent().Child(base)
	reserved := reservedIndexNames(dbPath.Disk(), defaultIndex)
	names := indexFileNames{dbNames: indexNames, prefixes: reserved.prefixes}
	lockName := base + indexLockSuffix
	recordName := base + mutationRecordSuffix
	for _, name := range reserved.files {
		actual, err := directory.names(name)
		if err != nil {
			return nil, err
		}
		names.files = append(names.files, actual...)
		if name == lockName && len(actual) == 1 {
			lockName = actual[0]
		}
		if name == recordName {
			for _, actualName := range actual {
				if actualName != name {
					names.prefixes = append(names.prefixes, actualName+indexTempSuffix)
				}
			}
		}
	}
	if err := directory.addTemporaryNames(&names, base, recordName); err != nil {
		return nil, err
	}
	return &indexFileMatcher{
		dbPath: dbPath, lockPath: dbPath.Parent().Child(lockName),
		parent: parent, parentInfo: parentInfo, names: names, parents: make(map[disk.Path]bool),
	}, nil
}

type directoryEntries struct {
	parent  disk.Path
	entries []os.DirEntry
	infos   map[string]os.FileInfo
}

func (d *directoryEntries) addTemporaryNames(names *indexFileNames, dbName, recordName string) error {
	if len(d.entries) == 0 {
		return nil
	}
	db, err := d.info(dbName)
	if err != nil || db == nil {
		return err
	}
	record, err := d.info(recordName)
	if err != nil {
		return err
	}
	for _, entry := range d.entries {
		name := entry.Name()
		if !strings.Contains(name, indexTempSuffix) || names.contains(name) {
			continue
		}
		matches, err := d.matchesTemporaryName(name, db, record)
		if err != nil {
			return err
		}
		if matches {
			if names.temporaryFiles == nil {
				names.temporaryFiles = make(map[string]bool)
			}
			names.temporaryFiles[name] = true
		}
	}
	return nil
}

func (d *directoryEntries) matchesTemporaryName(name string, db, record os.FileInfo) (bool, error) {
	for stem := name; ; {
		split := strings.LastIndex(stem, indexTempSuffix)
		if split <= 0 {
			return false, nil
		}
		stem = stem[:split]
		info, err := d.info(stem)
		if err != nil {
			return false, err
		}
		if info != nil && (os.SameFile(info, db) || record != nil && os.SameFile(info, record)) {
			return true, nil
		}
		if dbStem, ok := strings.CutSuffix(stem, mutationRecordSuffix); ok && dbStem != "" {
			info, err := d.info(dbStem)
			if err != nil {
				return false, err
			}
			if info != nil && os.SameFile(info, db) {
				return true, nil
			}
		}
	}
}

func (d *directoryEntries) names(name string) ([]string, error) {
	if len(d.entries) == 0 {
		return []string{name}, nil
	}
	selected, err := d.info(name)
	if err != nil {
		return nil, err
	}
	if selected == nil {
		return []string{name}, nil
	}
	for _, entry := range d.entries {
		if entry.Name() == name {
			return []string{name}, nil
		}
	}
	var names []string
	for _, entry := range d.entries {
		info, err := d.cachedInfo(entry.Name(), entry.Info)
		if err != nil {
			return nil, err
		}
		if info != nil && os.SameFile(selected, info) {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return []string{name}, nil
	}
	return names, nil
}

func (d *directoryEntries) info(name string) (os.FileInfo, error) {
	return d.cachedInfo(name, func() (os.FileInfo, error) {
		return disk.Lstat(disk.Join(d.parent, name))
	})
}

func (d *directoryEntries) cachedInfo(name string, readInfo func() (os.FileInfo, error)) (os.FileInfo, error) {
	if info, ok := d.infos[name]; ok {
		return info, nil
	}
	info, err := readInfo()
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if d.infos == nil {
		d.infos = make(map[string]os.FileInfo)
	}
	d.infos[name] = info
	return info, nil
}

func (m *indexFileMatcher) matches(path disk.Path) (bool, error) {
	if !m.names.contains(disk.Base(path)) {
		return false, nil
	}
	return m.matchesParent(disk.Dir(path))
}

func (m *indexFileMatcher) matchesParent(parent disk.Path) (bool, error) {
	if parent == m.parent {
		return true, nil
	}
	if same, ok := m.parents[parent]; ok {
		return same, nil
	}
	if m.parentInfo == nil {
		return false, nil
	}
	// Resolve directory aliases only for names that could be index resources.
	info, err := disk.Stat(parent)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	same := info != nil && os.SameFile(m.parentInfo, info)
	m.parents[parent] = same
	return same, nil
}

func (m *indexFileMatcher) reject(path vaultpath.Path, diskPaths *vaultDiskPathResolver) error {
	diskPath, err := deleteDiskPath(diskPaths, path)
	if err != nil {
		return err
	}
	protected, err := m.matches(diskPath)
	if err != nil {
		return err
	}
	if protected {
		return selectedIndexResourceError(path)
	}
	return nil
}

func (m *indexFileMatcher) rejectDBEntry(path vaultpath.Path, diskEntry disk.Path) error {
	if !slices.Contains(m.names.dbNames, disk.Base(diskEntry)) {
		return nil
	}
	protected, err := m.matchesParent(disk.Dir(diskEntry))
	if err != nil {
		return err
	}
	if protected {
		return selectedIndexResourceError(path)
	}
	return nil
}

func selectedIndexResourceError(path vaultpath.Path) error {
	return fmt.Errorf("selected index resource cannot be registered or mutated: %s", path)
}
