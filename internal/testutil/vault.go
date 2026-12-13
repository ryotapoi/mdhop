package testutil

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type vaultEntry struct {
	mode    os.FileMode
	modTime time.Time
	content string
}

func AssertVaultUntouched(t *testing.T, vault, index string, operation func()) {
	t.Helper()
	before := snapshotVault(t, vault, index)
	defer func() {
		after := snapshotVault(t, vault, index)
		for _, path := range slices.Sorted(maps.Keys(before)) {
			got, exists := after[path]
			if !exists {
				t.Errorf("operation removed %s", path)
			} else if got != before[path] {
				t.Errorf("operation changed %s", path)
			}
			delete(after, path)
		}
		for _, path := range slices.Sorted(maps.Keys(after)) {
			t.Errorf("operation created %s", path)
		}
	}()
	operation()
}

func snapshotVault(t *testing.T, vault, index string) map[string]vaultEntry {
	t.Helper()
	entries := make(map[string]vaultEntry)
	record := func(path string, d os.DirEntry) error {
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := vaultEntry{mode: info.Mode()}
		switch {
		case info.Mode().IsRegular():
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry.content = string(content)
			entry.modTime = info.ModTime()
		case info.Mode()&os.ModeSymlink != 0:
			entry.content, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		entries[path] = entry
		return nil
	}
	err := filepath.WalkDir(vault, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return record(path, d)
	})
	if err != nil {
		t.Fatal(err)
	}
	dir, base := filepath.Split(index)
	indexEntries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, d := range indexEntries {
		if d.Name() == base || strings.HasPrefix(d.Name(), base+".") || strings.HasPrefix(d.Name(), base+"-") {
			if err := record(filepath.Join(dir, d.Name()), d); err != nil {
				t.Fatal(err)
			}
		}
	}
	return entries
}
