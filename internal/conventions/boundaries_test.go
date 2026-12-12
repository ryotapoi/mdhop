package conventions

import (
	"go/ast"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gobwas/glob"
	"gopkg.in/yaml.v3"
)

type importBoundaryRule struct {
	Files []string
	Deny  []struct{ Pkg, Desc string }
}

type sourceBoundaryRules struct {
	Linters struct {
		Settings struct {
			Depguard struct {
				Rules map[string]importBoundaryRule
			}
			Forbidigo struct {
				Forbid []struct{ Pattern, Pkg, Msg string }
			}
		}
		Exclusions struct {
			Rules []struct {
				Linters    []string
				Path       string
				PathExcept string `yaml:"path-except"`
				Text       string
			}
		}
	}
}

func TestSourceBoundariesOutsideLintCoverage(t *testing.T) {
	root := repoRoot(t)
	rules := readSourceBoundaryRules(t, root)
	for _, violation := range checkSourceBoundaries(t, root, rules, productionFiles(t, "cmd", "internal")) {
		t.Errorf("%s: %s (%s)", violation.position, violation.message, violation.linter)
	}
}

type sourceBoundaryViolation struct {
	position token.Position
	message  string
	linter   string
}

func readSourceBoundaryRules(t *testing.T, root string) sourceBoundaryRules {
	t.Helper()
	config, err := os.ReadFile(filepath.Join(root, ".golangci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var rules sourceBoundaryRules
	if err := yaml.Unmarshal(config, &rules); err != nil {
		t.Fatal(err)
	}
	return rules
}

func checkSourceBoundaries(t *testing.T, root string, rules sourceBoundaryRules, files []sourceFile) []sourceBoundaryViolation {
	t.Helper()
	const activeFiles = `{{range .GoFiles}}{{$.Dir}}/{{.}}{{"\n"}}{{end}}{{range .CgoFiles}}{{$.Dir}}/{{.}}{{"\n"}}{{end}}`
	cmd := exec.Command("go", "list", "-f", activeFiles, "./cmd/...", "./internal/...")
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, output)
	}
	loaded := make(map[string]bool)
	for _, path := range strings.Split(string(output), "\n") {
		loaded[filepath.ToSlash(path)] = true
	}

	var violations []sourceBoundaryViolation
	for _, file := range files {
		active := loaded[filepath.ToSlash(filepath.Join(root, file.path))]
		fileViolations := file.importViolationsOutsideLint(t, rules.Linters.Settings.Depguard.Rules, active)
		if !active {
			fileViolations = append(fileViolations, file.forbidigoViolations(rules)...)
		}
		if len(fileViolations) > 0 {
			suppressions := file.lintSuppressionRanges()
			for _, violation := range fileViolations {
				if !violation.suppressedBy(suppressions) {
					violations = append(violations, violation)
				}
			}
		}
	}
	return violations
}

func (f sourceFile) forbidigoViolations(rules sourceBoundaryRules) []sourceBoundaryViolation {
	var violations []sourceBoundaryViolation
	for _, forbid := range rules.Linters.Settings.Forbidigo.Forbid {
		if !regexp.MustCompile(forbid.Pkg).MatchString("os") || rules.excludesForbidigo(f.path, forbid.Msg) {
			continue
		}
		pattern := regexp.MustCompile(forbid.Pattern)
		f.selectors("os", func(name string, node ast.Node) {
			if pattern.MatchString("os." + name) {
				violations = append(violations, sourceBoundaryViolation{
					position: f.fset.Position(node.Pos()),
					message:  "use of os." + name + " forbidden. " + forbid.Msg,
					linter:   "forbidigo",
				})
			}
		})
	}
	return violations
}

func (f sourceFile) importViolationsOutsideLint(t *testing.T, rules map[string]importBoundaryRule, active bool) []sourceBoundaryViolation {
	t.Helper()
	var violations []sourceBoundaryViolation
	for _, spec := range f.ast.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatalf("%s: %v", f.position(spec), err)
		}
		// depguard matches import literal text, so check raw and escaped literals by their value.
		if active && strconv.Quote(path) == spec.Path.Value {
			continue
		}
		for _, rule := range rules {
			if !rule.matchesFile(f.path) {
				continue
			}
			for _, deny := range rule.Deny {
				prefix, exact := strings.CutSuffix(deny.Pkg, "$")
				if (exact && path == prefix) || (!exact && strings.HasPrefix(path, prefix)) {
					violations = append(violations, sourceBoundaryViolation{
						position: f.fset.Position(spec.Pos()),
						message:  "forbidden import " + path + ". " + deny.Desc,
						linter:   "depguard",
					})
				}
			}
		}
	}
	return violations
}

func (r importBoundaryRule) matchesFile(path string) bool {
	included := false
	for _, file := range r.Files {
		pattern, excluded := strings.CutPrefix(file, "!")
		pattern = strings.TrimPrefix(pattern, "${base-path}/")
		pattern = strings.NewReplacer("$all", "**/*.go", "$test", "**/*_test.go").Replace(pattern)
		if glob.MustCompile(pattern, '/').Match(path) {
			if excluded {
				return false
			}
			included = true
		}
	}
	return included
}

func (r sourceBoundaryRules) excludesForbidigo(path, message string) bool {
	for _, rule := range r.Linters.Exclusions.Rules {
		if slices.Contains(rule.Linters, "forbidigo") &&
			(rule.Path == "" || regexp.MustCompile(rule.Path).MatchString(path)) &&
			(rule.PathExcept == "" || !regexp.MustCompile(rule.PathExcept).MatchString(path)) &&
			(rule.Text == "" || regexp.MustCompile(rule.Text).MatchString(message)) {
			return true
		}
	}
	return false
}
