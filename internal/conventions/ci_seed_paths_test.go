package conventions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCISeedPathsForIndexAndResolverPackages(t *testing.T) {
	script := filepath.Join(repoRoot(t), "scripts", "ci-seed-paths.sh")
	for _, tc := range []struct {
		path string
		want string
	}{
		{"internal/indexdb/connection.go", "mutation=true\nincremental=true"},
		{"internal/linkparse/parse.go", "mutation=true\nincremental=true"},
		{"internal/resolution/resolve.go", "mutation=true\nincremental=true"},
		{"docs/requirements.md", "mutation=false\nincremental=false"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			root := t.TempDir()
			run := func(name string, args ...string) string {
				t.Helper()
				cmd := exec.Command(name, args...)
				cmd.Dir = root
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s %v: %v\n%s", name, args, err, output)
				}
				return strings.TrimSpace(string(output))
			}
			run("git", "init", "-q")
			run("git", "config", "user.name", "Seed Path Fixture")
			run("git", "config", "user.email", "fixture@example.invalid")
			run("git", "-c", "commit.gpgsign=false", "commit", "-qm", "base", "--allow-empty")
			base := run("git", "rev-parse", "HEAD")
			path := filepath.Join(root, tc.path)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("fixture\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run("git", "add", "--", tc.path)
			run("git", "-c", "commit.gpgsign=false", "commit", "-qm", "change")
			t.Setenv(commentBudgetBaseEnv, base)
			if got := run("bash", script); got != tc.want {
				t.Fatalf("gate selection = %q, want %q", got, tc.want)
			}
		})
	}
}
