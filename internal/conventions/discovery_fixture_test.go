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

func TestProcessOutputRequiresReservationHelper(t *testing.T) {
	for _, tc := range []struct {
		name           string
		dir            string
		commandPackage string
		testPackage    string
		function       string
		wantMissing    bool
	}{
		{"present", "cmd/mdhop", "main", "main", "reserveProcessOutput", false},
		{"directory renamed", "cmd/renamed", "main", "main", "reserveProcessOutput", true},
		{"package renamed", "cmd/mdhop", "renamed", "renamed", "reserveProcessOutput", true},
		{"identifier renamed", "cmd/mdhop", "main", "main", "renamed", true},
		{"external test package", "cmd/mdhop", "main", "main_test", "reserveProcessOutput", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeDiscoveryFixture(t, root, "go.mod", "module example.org/discovery\n\ngo 1.27\n")
			writeDiscoveryFixture(t, root, filepath.Join(tc.dir, "command.go"), "package "+tc.commandPackage+"\nfunc main() {}\n")
			writeDiscoveryFixture(t, root, filepath.Join(tc.dir, "reserve_test.go"), "package "+tc.testPackage+"\nfunc "+tc.function+"() {}\n")
			writeDiscoveryFixture(t, root, "cmd/other/command.go", "package main\nfunc main() {}\nfunc reserveProcessOutput() {}\n")
			violations := processOutputViolations(typedSources(t, root, true, "cmd"))
			if !tc.wantMissing {
				if len(violations) != 0 {
					t.Fatalf("processOutputViolations = %v, want no violations", violations)
				}
				return
			}
			if len(violations) != 1 || violations[0].position.Filename != "cmd/mdhop" ||
				!strings.Contains(violations[0].message, "missing reserveProcessOutput") {
				t.Fatalf("processOutputViolations = %v, want missing reserveProcessOutput diagnostic", violations)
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
