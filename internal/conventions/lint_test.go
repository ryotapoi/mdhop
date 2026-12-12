package conventions

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type lintLocation struct {
	file   string
	line   int
	linter string
}

func lintFixtureRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "internal", "conventions", "testdata", "violations", "golangci")
}

func TestGolangciLintBoundaryAndSuppressionRules(t *testing.T) {
	root := repoRoot(t)
	temp := t.TempDir()
	binary := filepath.Join(temp, "golangci-lint")
	build := exec.Command("go", "build", "-modfile=tools/go.mod", "-o", binary, "github.com/golangci/golangci-lint/v2/cmd/golangci-lint")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build pinned linter: %v\n%s", err, output)
	}
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			cmd := exec.Command(binary, "run", "--allow-parallel-runners", "--config", filepath.Join(root, ".golangci.yml"),
				"--output.json.path", "stdout", "--output.text.path", "", "--show-stats=false")
			cmd.Dir = lintFixtureRoot(t)
			cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0", "GOLANGCI_LINT_CACHE="+filepath.Join(temp, "cache"))
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			output, err := cmd.Output()
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("lint fixture: expected issues exit code 1, got %v\n%s\n%s", err, output, &stderr)
			}
			var result struct {
				Issues []struct {
					FromLinter string
					Text       string
					Pos        token.Position
				}
			}
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatalf("parse lint diagnostics: %v\n%s\n%s", err, output, &stderr)
			}
			want := expectedLintDiagnostics(goos)
			for _, issue := range result.Issues {
				location := lintLocation{filepath.ToSlash(issue.Pos.Filename), issue.Pos.Line, issue.FromLinter}
				expectDiagnostic(t, want, location, issue.Text)
			}
			for location, text := range want {
				t.Errorf("missing %v with %q", location, text)
			}
		})
	}
}

func expectedLintDiagnostics(goos string) map[lintLocation]string {
	want := map[lintLocation]string{
		{"cmd/violations/violations.go", 14, "forbidigo"}:        "Use internal/disk with a disk.Path",
		{"internal/disk/boundary.go", 7, "forbidigo"}:            "Return values or errors instead",
		{"cmd/violations/violations.go", 4, "depguard"}:          "Add or use a core API",
		{"cmd/violations/violations.go", 5, "depguard"}:          "Add or use a core API",
		{"cmd/violations/violations.go", 7, "depguard"}:          "Pass them to core",
		{"cmd/violations/violations.go", 9, "depguard"}:          "Use a production API",
		{"cmd/violations/violations.go", 10, "depguard"}:         "Add or use a core API",
		{"cmd/violations/violations.go", 11, "depguard"}:         "Add or use a core API",
		{"internal/violations/violations.go", 4, "depguard"}:     "Pass parsed values",
		{"internal/violations/violations.go", 7, "depguard"}:     "Use a production API",
		{"internal/violations/suppressions.go", 6, "nolintlint"}: "specific linter",
		{"internal/violations/suppressions.go", 7, "nolintlint"}: "explanation",
		{"internal/violations/suppressions.go", 8, "nolintlint"}: "explanation",
	}
	if goos == "linux" {
		want[lintLocation{"internal/violations/platform_linux.go", 8, "forbidigo"}] = "Use internal/disk with a disk.Path"
		want[lintLocation{"internal/violations/platform_linux.go", 11, "nolintlint"}] = "explanation"
	} else {
		want[lintLocation{"internal/violations/platform_darwin.go", 5, "forbidigo"}] = "Use internal/disk with a disk.Path"
	}
	for line := 11; line <= 15; line++ {
		want[lintLocation{"internal/violations/violations.go", line, "forbidigo"}] = "Return values or errors instead"
	}
	for line := 16; line <= 37; line++ {
		want[lintLocation{"internal/violations/violations.go", line, "forbidigo"}] = "Use internal/disk with a disk.Path"
	}
	return want
}

func TestBoundaryRulesForSourcesOutsideLintCoverage(t *testing.T) {
	t.Setenv("GOOS", "darwin")
	t.Setenv("CGO_ENABLED", "0")
	fixture := lintFixtureRoot(t)
	rules := readSourceBoundaryRules(t, repoRoot(t))
	files := append(goFilesAt(t, fixture, "cmd", false), goFilesAt(t, fixture, "internal", false)...)
	want := map[lintLocation]string{
		{"cmd/violations/raw.go", 3, "depguard"}:                   "Pass them to core",
		{"internal/violations/platform_linux.go", 8, "forbidigo"}:  "Use internal/disk with a disk.Path",
		{"internal/violations/platform_linux.go", 11, "forbidigo"}: "Use internal/disk with a disk.Path",
		{"internal/violations/platform_other.go", 6, "depguard"}:   "Pass parsed values",
		{"internal/violations/platform_other.go", 10, "forbidigo"}: "Use internal/disk with a disk.Path",
	}
	for _, violation := range checkSourceBoundaries(t, fixture, rules, files) {
		path, err := filepath.Rel(fixture, violation.position.Filename)
		if err != nil {
			t.Fatal(err)
		}
		location := lintLocation{filepath.ToSlash(path), violation.position.Line, violation.linter}
		expectDiagnostic(t, want, location, violation.message)
	}
	for location, text := range want {
		t.Errorf("missing %v with %q", location, text)
	}
}

func TestLintSuppressionGuardForFixtures(t *testing.T) {
	fixture := lintFixtureRoot(t)
	files := goFilesAt(t, fixture, "internal", true)
	want := map[lintLocation]string{
		{"internal/violations/suppressions.go", 10, "suppression guard"}: "must not disable nolintlint",
		{"internal/violations/suppressions.go", 11, "suppression guard"}: "write nolint directly after //",
	}
	for _, violation := range lintSuppressionGuardViolations(files) {
		path, err := filepath.Rel(fixture, violation.position.Filename)
		if err != nil {
			t.Fatal(err)
		}
		location := lintLocation{filepath.ToSlash(path), violation.position.Line, violation.linter}
		expectDiagnostic(t, want, location, violation.message)
	}
	for location, text := range want {
		t.Errorf("missing %v with %q", location, text)
	}
}

func expectDiagnostic(t *testing.T, want map[lintLocation]string, location lintLocation, text string) {
	t.Helper()
	expected, ok := want[location]
	if !ok || !strings.Contains(text, expected) {
		t.Errorf("unexpected %v: %s", location, text)
		return
	}
	delete(want, location)
}
