package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// --- Test 1: from not registered in DB → error ---
func TestMove_NotRegistered(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	_, err := Move(vault, MoveOptions{From: "Z.md", To: "W.md"})
	if err == nil {
		t.Fatal("expected error for unregistered file")
	}
	if !strings.Contains(err.Error(), "not registered") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Test 2: to already registered in DB → error ---
func TestMove_TargetExists(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	_, err := Move(vault, MoveOptions{From: "A.md", To: "B.md"})
	if err == nil {
		t.Fatal("expected error for already registered destination")
	}
	if !strings.Contains(err.Error(), "already registered") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Test 3: to exists on disk (from also on disk) → error ---
func TestMove_TargetExistsOnDisk(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}
	_, err := Move(vault, MoveOptions{From: "A.md", To: "C.md"})
	if err == nil {
		t.Fatal("expected error for destination existing on disk")
	}
	if !strings.Contains(err.Error(), "already exists on disk") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestMove_VaultEscape(t *testing.T) {
	t.Run("from escapes vault", func(t *testing.T) {
		vault := newMoveVault(t, map[string]string{
			"a.md": "content\n",
		})

		_, err := Move(vault, MoveOptions{From: "../outside.md", To: "sub/a.md"})
		if err == nil || !strings.Contains(err.Error(), "escapes vault") {
			t.Fatalf("expected source vault escape error, got: %v", err)
		}
	})

	t.Run("to escapes vault", func(t *testing.T) {
		vault := newMoveVault(t, map[string]string{
			"a.md": "content\n",
		})

		_, err := Move(vault, MoveOptions{From: "a.md", To: "../outside.md"})
		if err == nil || !strings.Contains(err.Error(), "escapes vault") {
			t.Fatalf("expected destination vault escape error, got: %v", err)
		}
		if !fileExists(disk.Path(filepath.Join(vault, "a.md"))) {
			t.Fatal("source file should remain in vault after rejected move")
		}
		if fileExists(disk.Path(filepath.Join(filepath.Dir(vault), "outside.md"))) {
			t.Fatal("move must not create destination outside the vault")
		}
	})

	t.Run("absolute paths are rejected", func(t *testing.T) {
		vault := newMoveVault(t, map[string]string{
			"a.md": "content\n",
		})

		_, err := Move(vault, MoveOptions{From: filepath.Join(vault, "a.md"), To: "sub/a.md"})
		if err == nil || !strings.Contains(err.Error(), "vault-relative") {
			t.Fatalf("expected absolute source path error, got: %v", err)
		}
		_, err = Move(vault, MoveOptions{From: "a.md", To: filepath.Join(vault, "sub", "a.md")})
		if err == nil || !strings.Contains(err.Error(), "vault-relative") {
			t.Fatalf("expected absolute destination path error, got: %v", err)
		}
	})
}

// --- Test 11: mkdir auto-creation ---
func TestMove_MkdirAuto(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Move A.md to deep/nested/A.md — directories should be auto-created.
	_, err := Move(vault, MoveOptions{From: "A.md", To: "deep/nested/A.md"})
	if err != nil {
		t.Fatalf("move: %v", err)
	}

	if !fileExists(disk.Path(filepath.Join(vault, "deep", "nested", "A.md"))) {
		t.Error("deep/nested/A.md should exist after move")
	}
}

// --- Test 12: stale from file → error ---
func TestMove_StaleFromError(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	writeStaleTestFile(t, filepath.Join(vault, "A.md"), []byte("modified\n"))

	_, err := Move(vault, MoveOptions{From: "A.md", To: "X.md"})
	if err == nil {
		t.Fatal("expected stale error")
	}
	if !strings.Contains(err.Error(), "stale") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Test 16: both from and to absent on disk ---
func TestMove_BothAbsentOnDisk(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.Remove(filepath.Join(vault, "A.md")); err != nil {
		t.Fatalf("remove A.md: %v", err)
	}

	// X.md doesn't exist on disk either → default case.
	_, err := Move(vault, MoveOptions{From: "A.md", To: "X.md"})
	if err == nil {
		t.Fatal("expected error when both from and to are absent on disk")
	}
	if !strings.Contains(err.Error(), "source file not found on disk") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Test 17: same path → error ---
func TestMove_SamePath(t *testing.T) {
	vault := copyVault(t, "vault_move_error")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Move(vault, MoveOptions{From: "A.md", To: "A.md"})
	if err == nil {
		t.Fatal("expected error for same source and destination")
	}
	if !strings.Contains(err.Error(), "source and destination are the same") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Test 19: already-moved stale file → error ---
func TestMove_AlreadyMovedStale(t *testing.T) {
	vault := copyVault(t, "vault_move_basic")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Simulate user already moved and then edited the file.
	if err := os.MkdirAll(filepath.Join(vault, "newsub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(vault, "A.md"), filepath.Join(vault, "newsub", "A.md")); err != nil {
		t.Fatal(err)
	}

	writeStaleTestFile(t, filepath.Join(vault, "newsub", "A.md"), []byte("modified content\n"))

	_, err := Move(vault, MoveOptions{From: "A.md", To: "newsub/A.md"})
	if err == nil {
		t.Fatal("expected stale error for already-moved file")
	}
	if !strings.Contains(err.Error(), "moved file is stale") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Test 20: already moved on disk (from absent, to present) ---
func TestMove_AlreadyMoved(t *testing.T) {
	vault := copyVault(t, "vault_move_basic")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Simulate user already did: mv A.md sub/A.md
	if err := os.MkdirAll(filepath.Join(vault, "newsub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(vault, "A.md"), filepath.Join(vault, "newsub", "A.md")); err != nil {
		t.Fatal(err)
	}

	// Now run move — should detect already-moved state and just update DB + rewrite links.
	result, err := Move(vault, MoveOptions{From: "A.md", To: "newsub/A.md"})
	if err != nil {
		t.Fatalf("move (already moved): %v", err)
	}

	if !fileExists(disk.Path(filepath.Join(vault, "newsub", "A.md"))) {
		t.Error("newsub/A.md should exist")
	}
	if fileExists(disk.Path(filepath.Join(vault, "A.md"))) {
		t.Error("A.md should not exist")
	}

	notes := queryNodes(t, dbPath(vault), "note")
	var found bool
	for _, n := range notes {
		if n.path == "newsub/A.md" {
			found = true
		}
	}
	if !found {
		t.Error("DB should contain newsub/A.md")
	}

	// C.md had [link to A](./A.md) — path link should be rewritten.
	var cRewritten bool
	for _, rw := range result.Rewritten {
		if rw.File == "C.md" && rw.OldLink == "[link to A](./A.md)" {
			cRewritten = true
		}
	}
	if !cRewritten {
		t.Error("C.md path link should be rewritten even for already-moved case")
	}
}

func TestMove_AlreadyMovedWithDanglingSource(t *testing.T) {
	const (
		from          = "A.md"
		to            = "B.md"
		missingTarget = "missing"
		note          = "# A\n"
		reference     = "[link](./A.md)\n"
	)
	files := map[string]string{from: note, "Ref.md": reference}
	vault := newMoveVault(t, files)
	oldPath := filepath.Join(vault, from)
	if err := os.Rename(oldPath, filepath.Join(vault, to)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(missingTarget, oldPath); err != nil {
		t.Fatal(err)
	}

	if _, err := Move(vault, MoveOptions{From: from, To: to}); !errors.Is(err, ErrAlreadyExistsOnDisk) {
		t.Fatalf("move error = %v, want %v", err, ErrAlreadyExistsOnDisk)
	}
	if target, err := os.Readlink(oldPath); err != nil || target != missingTarget {
		t.Errorf("source symlink target = %q, err = %v, want %q", target, err, missingTarget)
	}
	if got := readVaultFile(t, vault, to); got != note {
		t.Errorf("destination = %q, want %q", got, note)
	}
	if got := readVaultFile(t, vault, "Ref.md"); got != reference {
		t.Errorf("referring note = %q, want %q", got, reference)
	}
	assertMutationNotePaths(t, vault, files)
}
