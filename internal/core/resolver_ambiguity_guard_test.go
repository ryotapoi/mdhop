package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolverAmbiguityLeavesPublishedIndexIntact(t *testing.T) {
	const source = "Source.md"
	newVault := func(t *testing.T, files map[string]string) (string, func()) {
		t.Helper()
		vault := t.TempDir()
		files["mdhop.toml"] = "[build]\nwikilink_mode = 'strict'\n" + files["mdhop.toml"]
		writeInterpretationFiles(t, vault, files)
		buildVault(t, vault)
		before := mustReadFile(t, dbPath(vault))
		return vault, func() {
			t.Helper()
			if after := mustReadFile(t, dbPath(vault)); !bytes.Equal(before, after) {
				t.Fatal("ambiguity changed the published index")
			}
		}
	}
	t.Run("build and add preserve indexed edge", func(t *testing.T) {
		vault, unchanged := newVault(t, map[string]string{source: "[[A]]\n", "one/A.md": "# One"})
		buildTestWrite(t, vault, "two/A.md", "# Two")
		if _, err := BuildFull(vault); err == nil || !strings.Contains(err.Error(), "ambiguous link: A in Source.md (candidates: one/A.md, two/A.md)") {
			t.Fatalf("build = %v", err)
		}
		unchanged()
		if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"two/A.md"}}); !errors.Is(err, ErrAddingMakesAmbiguous) {
			t.Fatalf("add = %v", err)
		}
		unchanged()
		requireWikilinkTarget(t, vault, source, "[[A]]", "one/A.md", 1)
	})
	t.Run("update refuses an ambiguous new occurrence", func(t *testing.T) {
		vault, unchanged := newVault(t, map[string]string{source: "[[one/A]]\n", "one/A.md": "# One", "two/A.md": "# Two"})
		buildTestWrite(t, vault, source, "[[A]]\n")
		if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{source}}); !errors.Is(err, ErrAmbiguousLink) ||
			!strings.Contains(err.Error(), "(candidates: one/A.md, two/A.md)") {
			t.Fatalf("update = %v", err)
		}
		unchanged()
		requireWikilinkTarget(t, vault, source, "[[one/A]]", "one/A.md", 1)
	})
	t.Run("move protects a raw frontmatter link", func(t *testing.T) {
		vault, unchanged := newVault(t, map[string]string{
			source:       "---\nrelated: A\n---\n",
			"A.md":       "# Root",
			"one/A.md":   "# One",
			"mdhop.toml": "[meta]\nlink_keys = ['related']\n",
		})
		if _, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: "one/deep/A.md"}); !errors.Is(err, ErrAmbiguousLink) {
			t.Fatalf("move = %v", err)
		}
		unchanged()
		if got := string(mustReadFile(t, filepath.Join(vault, "A.md"))); got != "# Root" {
			t.Fatalf("move changed source body to %q", got)
		}
		if _, err := os.Stat(filepath.Join(vault, "one/deep/A.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("move touched its destination: %v", err)
		}
		requireWikilinkTarget(t, vault, source, "A", "A.md", 2)
	})
}
