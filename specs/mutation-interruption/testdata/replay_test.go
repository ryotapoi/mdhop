package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplayMutationInterruption(t *testing.T) {
	const oldLink = "[A](/old/A.md)\n"
	const newLink = "[A](/new/A.md)\n"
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
