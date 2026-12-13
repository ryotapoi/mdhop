//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const testPlatformReasonCacheDiskUsageNonwindows = "removing a directory entry while inspecting it uses non-Windows filesystem semantics"

func TestCacheDiskUsageSkipsEntryRemovedAfterReadDir(t *testing.T) {
	root := t.TempDir()
	name := "index.sqlite.tmp-123"
	writeVaultFile(t, root, name, "temporary index")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}

	size, err := cacheEntryDiskUsage(entries[0])
	if err != nil || size != 0 {
		t.Errorf("removed entry size = %d, error = %v, want 0, nil", size, err)
	}
}

func TestCacheDiskUsageReturnsErrorForMissingRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}

	_, err := cacheDiskUsage(root)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing cache root error = %v, want os.ErrNotExist", err)
	}
}
