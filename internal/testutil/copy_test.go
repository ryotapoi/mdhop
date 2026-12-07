package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyDirPreservesSymlinks(t *testing.T) {
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "notes", "target.md"), []byte("note"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := []struct {
		name   string
		target string
	}{
		{"file-link", "./notes/target.md"},
		{"dir-link", "./notes"},
		{"dangling-link", "./missing.md"},
	}
	for _, link := range links {
		if err := os.Symlink(link.target, filepath.Join(src, link.name)); err != nil {
			t.Fatal(err)
		}
	}

	dst := filepath.Join(t.TempDir(), "copy")
	if err := CopyDir(src, dst); err != nil {
		t.Fatalf("CopyDir: %v", err)
	}
	for _, link := range links {
		got, err := os.Readlink(filepath.Join(dst, link.name))
		if err != nil {
			t.Error(err)
			continue
		}
		if got != link.target {
			t.Errorf("Readlink(%q) = %q, want %q", link.name, got, link.target)
		}
	}
}
