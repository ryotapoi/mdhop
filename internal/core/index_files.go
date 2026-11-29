package core

import (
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
		files:    []string{index, index + indexLockSuffix, index + "-journal", index + "-wal", index + "-shm", record, index + indexHardlinksSuffix},
		prefixes: []string{index + ".tmp-", record + ".tmp-", index + indexHardlinksSuffix + ".tmp-"},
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
	dbPath       string
	defaultIndex bool
	parent       string
	parentInfo   os.FileInfo
	names        indexFileNames
	entries      []os.FileInfo
	linkedDB     os.FileInfo
	previous     map[indexFileIdentity]bool
	seen         map[indexFileIdentity]bool
	parents      map[string]bool
}

func newIndexFileMatcher(dbPath string, defaultIndex bool) *indexFileMatcher {
	return &indexFileMatcher{dbPath: dbPath, defaultIndex: defaultIndex, parents: make(map[string]bool)}
}

func (m *indexFileMatcher) load() error {
	parent := filepath.Dir(m.dbPath)
	info, err := os.Stat(parent)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	m.parentInfo = info
	m.names = reservedIndexNames(m.dbPath, m.defaultIndex)
	for _, name := range m.names.files {
		info, err := os.Lstat(filepath.Join(parent, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		m.entries = append(m.entries, info)
		if name == filepath.Base(m.dbPath) && info.Mode().IsRegular() && hasIndexHardlinks(info) {
			m.linkedDB = info
		}
	}
	m.previous, err = loadIndexHardlinks(m.dbPath)
	if err != nil {
		return err
	}
	m.parent = parent
	return nil
}

func (m *indexFileMatcher) matches(path string) (bool, error) {
	if m.parent == "" {
		if err := m.load(); err != nil {
			return false, err
		}
	}
	parent := filepath.Dir(path)
	sameParent, known := m.parents[parent]
	if !known {
		absolute, err := filepath.Abs(parent)
		if err != nil {
			return false, err
		}
		sameParent = absolute == m.parent
		if !sameParent && m.parentInfo != nil {
			candidate, err := os.Stat(absolute)
			if err != nil && !os.IsNotExist(err) {
				return false, err
			}
			sameParent = candidate != nil && os.SameFile(m.parentInfo, candidate)
		}
		m.parents[parent] = sameParent
	}
	if sameParent && m.names.contains(filepath.Base(path)) {
		return true, nil
	}
	if m.linkedDB == nil && len(m.previous) == 0 && (!sameParent || len(m.entries) == 0) {
		return false, nil
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode().IsRegular() {
		activeLink := m.linkedDB != nil && os.SameFile(m.linkedDB, info)
		if activeLink || len(m.previous) > 0 {
			identity, err := identifyIndexFile(path, info)
			if err != nil {
				return false, err
			}
			if activeLink || m.previous[identity] {
				if m.seen == nil {
					m.seen = make(map[indexFileIdentity]bool)
				}
				m.seen[identity] = true
				return true, nil
			}
		}
	}
	if sameParent {
		for _, entry := range m.entries {
			if os.SameFile(entry, info) {
				return true, nil
			}
		}
	}
	return false, nil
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
