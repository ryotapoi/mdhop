package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func TestCacheVaultDirectorySpelling(t *testing.T) {
	parent, err := disk.EvalSymlinks(disk.FromOS(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	vault := filepath.Join(parent.String(), "Vault")
	if err := os.Mkdir(vault, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	readDir := disk.ReadDir
	t.Cleanup(func() { disk.ReadDir = readDir })
	parentReads := 0
	disk.ReadDir = func(path disk.Path) ([]os.DirEntry, error) {
		if path == parent {
			parentReads++
		}
		return readDir(path)
	}

	exactIndex, err := resolveDBPath(vault)
	if err != nil {
		t.Fatal(err)
	}
	if parentReads != 0 {
		t.Fatalf("exact spelling listed the parent directory %d times", parentReads)
	}
	alternate := filepath.Join(parent.String(), "vault")
	if _, err := os.Lstat(alternate); errors.Is(err, os.ErrNotExist) {
		t.Skip("filesystem distinguishes letter case")
	} else if err != nil {
		t.Fatal(err)
	}
	alternateIndex, err := resolveDBPath(alternate)
	if err != nil {
		t.Fatal(err)
	}
	if parentReads != 1 || alternateIndex != exactIndex {
		t.Fatalf("alternate spelling listed the parent %d times and resolved index %s; want one listing and %s",
			parentReads, alternateIndex, exactIndex)
	}
}
