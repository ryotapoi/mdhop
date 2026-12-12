package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func TestMovePreservesPermission(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[link](./B.md)\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(vault, "A.md"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Move A.md to sub/A.md — outgoing relative link gets rewritten.
	_, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: "sub/A.md"})
	if err != nil {
		t.Fatalf("move: %v", err)
	}

	info, err := os.Stat(filepath.Join(vault, "sub", "A.md"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Errorf("moved file perm = %o, want %o", perm, 0o640)
	}
}

func TestMove_RollbackRestoreFailureIsReturned(t *testing.T) {
	vault := newStrictMoveVault(t, map[string]string{
		"A.md":     "content\n",
		"Other.md": "[[A]]\n",
	})

	oldRename := mutation.TestHooks.Rename
	mutation.TestHooks.Rename = func(_, _ disk.Path) error {
		return errors.New("primary rename blocked")
	}
	t.Cleanup(func() { mutation.TestHooks.Rename = oldRename })

	oldRollbackWriteFile := mutation.TestHooks.Restore
	mutation.TestHooks.Restore = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		path := string(diskPath)
		if strings.HasSuffix(path, "Other.md") {
			return errors.New("restore blocked")
		}
		return oldRollbackWriteFile(diskPath, data, perm)
	}
	t.Cleanup(func() { mutation.TestHooks.Restore = oldRollbackWriteFile })

	_, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: "X.md"})
	if err == nil {
		t.Fatal("expected move to fail")
	}
	msg := err.Error()
	for _, want := range []string{
		"primary rename blocked",
		"rollback failed",
		"could not restore Other.md",
		"restore blocked",
		"mdhop build",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error missing %q:\n%s", want, msg)
		}
	}
}

func TestMove_ExternalRewriteRollbackFailureIsReturned(t *testing.T) {
	vault := newStrictMoveVault(t, map[string]string{
		"A.md":   "content\n",
		"One.md": "[[A]]\n",
		"Two.md": "[[A]]\n",
	})

	oldRewriteWriteFile := mutation.TestHooks.Write
	var writeCalls int
	mutation.TestHooks.Write = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		writeCalls++
		if writeCalls == 2 {
			if err := oldRewriteWriteFile(diskPath, data, perm); err != nil {
				return err
			}
			return errors.New("external rewrite blocked")
		}
		return oldRewriteWriteFile(diskPath, data, perm)
	}
	t.Cleanup(func() { mutation.TestHooks.Write = oldRewriteWriteFile })

	oldRollbackWriteFile := mutation.TestHooks.Restore
	mutation.TestHooks.Restore = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { mutation.TestHooks.Restore = oldRollbackWriteFile })

	_, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: "X.md"})
	if err == nil {
		t.Fatal("expected move to fail")
	}
	msg := err.Error()
	for _, want := range []string{
		"external rewrite blocked",
		"rollback failed",
		"could not restore",
		"restore blocked",
		"mdhop build",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error missing %q:\n%s", want, msg)
		}
	}
}
