package conventions

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSourcePathsRequireEachDirectory(t *testing.T) {
	root := t.TempDir()
	writeDiscoveryFixture(t, root, "internal/lib.go", "package lib\n")
	if err := os.Mkdir(filepath.Join(root, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := []string{"internal", "cmd"}
	path := writeDiscoveryFixture(t, root, "cmd/main.go", "package main\n")
	paths, err := sourcePaths(root, true, dirs)
	if err != nil || !slices.Contains(paths, path) {
		t.Fatalf("sourcePaths with Go files in both directories = %v, %v", paths, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := sourcePaths(root, true, dirs); err == nil || !strings.Contains(err.Error(), "under cmd") {
		t.Fatalf("sourcePaths with empty cmd directory = %v, want error naming cmd", err)
	}
}

func TestMarkdownFilesRequireEachInput(t *testing.T) {
	for _, tc := range []struct {
		entry string
		file  string
	}{
		{"AGENTS.md", "AGENTS.md"},
		{"docs", "docs/guide.md"},
		{".agents/skills", ".agents/skills/guide/SKILL.md"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			root := t.TempDir()
			for _, file := range []string{"AGENTS.md", "docs/guide.md", ".agents/skills/guide/SKILL.md"} {
				writeDiscoveryFixture(t, root, file, "# Guide\n")
			}
			files, err := markdownFiles(root, agentInstructionFiles...)
			if err != nil || len(files) != 3 || !slices.Contains(files, tc.file) {
				t.Fatalf("markdownFiles = %v, %v, want all three inputs", files, err)
			}
			path := filepath.Join(root, tc.file)
			if err := os.Rename(path, strings.TrimSuffix(path, ".md")+".txt"); err != nil {
				t.Fatal(err)
			}
			if _, err := markdownFiles(root, agentInstructionFiles...); err == nil || !strings.Contains(err.Error(), tc.entry) {
				t.Fatalf("markdownFiles without %s = %v, want error naming %s", tc.file, err, tc.entry)
			}
		})
	}
}

func writeDiscoveryFixture(t *testing.T, root, name, contents string) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
