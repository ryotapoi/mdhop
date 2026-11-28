package core

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplayMutationInterruption(t *testing.T) {
	const oldLink = "[A](/old/A.md)\n"
	const newLink = "[A](/new/A.md)\n"
	if vault := os.Getenv("MDHOP_REPLAY_VAULT"); vault != "" {
		normalWrite := rewriteWriteFile
		rewriteWriteFile = func(path string, content []byte, perm os.FileMode) error {
			if err := normalWrite(path, content, perm); err != nil {
				return err
			}
			os.Exit(99)
			return nil
		}
		_, err := Move(vault, MoveOptions{From: "old/A.md", To: "new/A.md"}, Locations{DBPath: os.Getenv("MDHOP_REPLAY_DB")})
		t.Fatalf("expected injected abrupt exit, got %v", err)
	}
	setup := func(t *testing.T) string {
		t.Helper()
		vault := t.TempDir()
		buildTestWrite(t, vault, "old/A.md", "A\n")
		buildTestWrite(t, vault, "Ref.md", oldLink)
		if _, err := Build(vault); err != nil {
			t.Fatal(err)
		}
		return vault
	}
	launch := func(t *testing.T, vault string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestReplayMutationInterruption$")
		cmd.Env = append(os.Environ(), "MDHOP_REPLAY_VAULT="+vault, "MDHOP_REPLAY_DB="+dbPath(vault))
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 99 {
			t.Fatalf("unexpected child result: %v %s", err, out)
		}
		body, err := os.ReadFile(filepath.Join(vault, "Ref.md"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(vault, "new/A.md")); !os.IsNotExist(err) {
			t.Fatalf("rename occurred: %v", err)
		}
		if string(body) != newLink {
			t.Fatalf("unexpected body: %s", body)
		}
	}
	t.Run("notification", func(t *testing.T) {
		vault := setup(t)
		launch(t, vault)
		result, err := Build(vault)
		if err != nil || len(result.Warnings) != 0 {
			t.Fatalf("expected silent build: %v %v", result, err)
		}
		edges := queryEdges(t, dbPath(vault), "Ref.md")
		if len(edges) != 1 || edges[0].rawLink != strings.TrimSpace(newLink) || edges[0].targetType != NodeTypePhantom {
			t.Fatalf("expected a phantom after successful build, got %+v", edges)
		}
	})
	t.Run("next-mutation", func(t *testing.T) {
		vault := setup(t)
		launch(t, vault)
		if _, err := Move(vault, MoveOptions{From: "old/A.md", To: "new/A.md"}); err != nil {
			t.Fatalf("expected silent retry of interrupted move: %v", err)
		}
	})
	t.Run("write-overwrites", func(t *testing.T) {
		vault := setup(t)
		normalWrite := rewriteWriteFile
		t.Cleanup(func() { rewriteWriteFile = normalWrite })
		rewriteWriteFile = func(path string, content []byte, perm os.FileMode) error {
			if err := os.WriteFile(path, []byte(oldLink+"external edit\n"), perm); err != nil {
				return err
			}
			return normalWrite(path, content, perm)
		}
		if _, err := Move(vault, MoveOptions{From: "old/A.md", To: "new/A.md"}); err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(vault, "Ref.md"))
		if err != nil || string(body) != newLink {
			t.Fatalf("expected lost external edit: %s %v", body, err)
		}
	})
	t.Run("rollback-overwrites", func(t *testing.T) {
		vault := setup(t)
		normalExec := rewriteTxExec
		t.Cleanup(func() { rewriteTxExec = normalExec })
		inject := errors.New("transaction failed")
		rewriteTxExec = func(_ dbExecer, _ string, _ ...any) (sql.Result, error) {
			if err := os.WriteFile(filepath.Join(vault, "Ref.md"), []byte(newLink+"external edit\n"), 0o644); err != nil {
				return nil, err
			}
			return nil, inject
		}
		if _, err := Move(vault, MoveOptions{From: "old/A.md", To: "new/A.md"}); !errors.Is(err, inject) {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(vault, "Ref.md"))
		if err != nil || string(body) != oldLink {
			t.Fatalf("expected lost external edit: %s %v", body, err)
		}
		edges := queryEdges(t, dbPath(vault), "Ref.md")
		if len(edges) != 1 || edges[0].targetKey != noteKey("old/A.md") {
			t.Fatalf("failed mutation published an index update: %+v", edges)
		}
	})
	t.Run("line-shift", func(t *testing.T) {
		vault := setup(t)
		buildTestWrite(t, vault, "Ref.md", "\n"+oldLink)
		if _, err := Move(vault, MoveOptions{From: "old/A.md", To: "new/A.md"}); err != nil {
			t.Fatal(err)
		}
		assertReplayStaleEdge(t, vault, oldLink, newLink)
	})
	t.Run("commit-after-save", func(t *testing.T) {
		vault := setup(t)
		normalWrite := rewriteWriteFile
		t.Cleanup(func() { rewriteWriteFile = normalWrite })
		rewriteWriteFile = func(path string, content []byte, perm os.FileMode) error {
			if err := normalWrite(path, content, perm); err != nil {
				return err
			}
			return os.WriteFile(path, []byte(oldLink), perm)
		}
		if _, err := Move(vault, MoveOptions{From: "old/A.md", To: "new/A.md"}); err != nil {
			t.Fatal(err)
		}
		assertReplayStaleEdge(t, vault, oldLink, newLink)
	})
}

func assertReplayStaleEdge(t *testing.T, vault, oldLink, newLink string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(vault, "Ref.md"))
	if err != nil || strings.TrimSpace(string(body)) != strings.TrimSpace(oldLink) {
		t.Fatalf("unexpected body: %s %v", body, err)
	}
	edges := queryEdges(t, dbPath(vault), "Ref.md")
	if len(edges) != 1 || edges[0].rawLink != strings.TrimSpace(newLink) {
		t.Fatalf("expected stale edge: %+v", edges)
	}
}
