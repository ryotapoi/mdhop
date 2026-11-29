package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type indexFileNames struct {
	files    []string
	prefixes []string
}

func reservedIndexNames(dbPath string, defaultIndex bool) indexFileNames {
	index := filepath.Base(dbPath)
	record := index + mutationRecordSuffix
	names := indexFileNames{
		files:    []string{index, index + indexLockSuffix, index + "-journal", index + "-wal", index + "-shm", record},
		prefixes: []string{index + ".tmp-", record + ".tmp-"},
	}
	if defaultIndex {
		names.files = append(names.files, cacheOriginName)
		names.prefixes = append(names.prefixes, cacheOriginName+".tmp-")
	}
	return names
}

func (n indexFileNames) contains(name string) bool {
	for _, file := range n.files {
		if name == file {
			return true
		}
	}
	for _, prefix := range n.prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

type indexFileMatcher struct {
	dbPath     string
	lockPath   string
	parent     string
	parentInfo os.FileInfo
	names      indexFileNames
	parents    map[string]bool
}

func resolveIndexFiles(vaultPath string, locations ...Locations) (*indexFileMatcher, error) {
	path, err := resolveDBPath(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	return newIndexFileMatcher(path, selectedLocations(locations).DBPath == "")
}

func newIndexFileMatcher(dbPath string, defaultIndex bool) (*indexFileMatcher, error) {
	parent, base := filepath.Dir(dbPath), filepath.Base(dbPath)
	parentInfo, err := os.Stat(parent)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	entries, err := os.ReadDir(parent)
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
	dbPath = filepath.Join(parent, base)
	reserved := reservedIndexNames(dbPath, defaultIndex)
	names := indexFileNames{files: indexNames, prefixes: reserved.prefixes}
	lockName := base + indexLockSuffix
	for _, name := range reserved.files[1:] {
		actual, err := directory.names(name)
		if err != nil {
			return nil, err
		}
		names.files = append(names.files, actual...)
		if name == lockName && len(actual) == 1 {
			lockName = actual[0]
		}
		if name == base+mutationRecordSuffix {
			for _, actualName := range actual {
				if actualName != name {
					names.prefixes = append(names.prefixes, actualName+".tmp-")
				}
			}
		}
	}
	return &indexFileMatcher{
		dbPath: dbPath, lockPath: filepath.Join(parent, lockName),
		parent: parent, parentInfo: parentInfo, names: names, parents: make(map[string]bool),
	}, nil
}

type directoryEntries struct {
	parent  string
	entries []os.DirEntry
	infos   map[string]os.FileInfo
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
		return os.Lstat(filepath.Join(d.parent, name))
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

func (m *indexFileMatcher) matches(path string) (bool, error) {
	if !m.names.contains(filepath.Base(path)) {
		return false, nil
	}
	parent := filepath.Dir(path)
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
	info, err := os.Stat(parent)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	same := info != nil && os.SameFile(m.parentInfo, info)
	m.parents[parent] = same
	return same, nil
}

func (m *indexFileMatcher) reject(path string, diskPaths *vaultDiskPathResolver) error {
	diskPath, err := deleteDiskPath(diskPaths, path)
	if err != nil {
		return err
	}
	protected, err := m.matches(diskPath)
	if err != nil {
		return err
	}
	if protected {
		return fmt.Errorf("selected index resource cannot be registered or mutated: %s", path)
	}
	return nil
}
