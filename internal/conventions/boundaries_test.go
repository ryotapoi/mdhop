package conventions

import (
	"go/ast"
	"go/types"
	"os"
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
	for _, violation := range checkSourceBoundaries(t, rules, repositorySources(t)) {
		t.Errorf("%s: %s (%s)", violation.position, violation.message, violation.linter)
	}
}

func TestTypedSourceBoundariesForFixtures(t *testing.T) {
	t.Setenv("GOOS", "darwin")
	t.Setenv("CGO_ENABLED", "0")
	fixture := violationFixtureRoot(t, "boundaries")
	rules := readSourceBoundaryRules(t, repoRoot(t))
	want := map[lintLocation]string{
		{"internal/app/dot_windows.go", 6, "forbidigo"}:      "use of os.Exit forbidden. Process exit and terminal I/O",
		{"internal/app/terminal_windows.go", 9, "forbidigo"}: "use of os.Stdout forbidden. Process exit and terminal I/O",
	}
	expectSourceDiagnostics(t, fixture, want, checkSourceBoundaries(t, rules, typedSources(t, fixture, false, "internal")))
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

func checkSourceBoundaries(t *testing.T, rules sourceBoundaryRules, files []sourceFile) []sourceDiagnostic {
	t.Helper()

	var violations []sourceDiagnostic
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		fileViolations := file.importViolationsOutsideLint(t, rules.Linters.Settings.Depguard.Rules, file.active)
		if !file.active {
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

func (f sourceFile) forbidigoViolations(rules sourceBoundaryRules) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, forbid := range rules.Linters.Settings.Forbidigo.Forbid {
		if !regexp.MustCompile(forbid.Pkg).MatchString("os") || rules.excludesForbidigo(f.path, forbid.Msg) {
			continue
		}
		pattern := regexp.MustCompile(forbid.Pattern)
		ast.Inspect(f.ast, func(node ast.Node) bool {
			expr, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			switch expr.(type) {
			case *ast.Ident, *ast.SelectorExpr:
			default:
				return true
			}
			object := f.object(expr)
			switch object.(type) {
			case *types.Var, *types.Func:
			default:
				return true
			}
			if packageObject(object, "os", object.Name()) && pattern.MatchString("os."+object.Name()) {
				violations = append(violations, sourceDiagnostic{
					position: f.fset.Position(expr.Pos()),
					message:  "use of os." + object.Name() + " forbidden. " + forbid.Msg,
					linter:   "forbidigo",
				})
				return false
			}
			return true
		})
	}
	return violations
}

func (f sourceFile) importViolationsOutsideLint(t *testing.T, rules map[string]importBoundaryRule, active bool) []sourceDiagnostic {
	t.Helper()
	var violations []sourceDiagnostic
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
					violations = append(violations, sourceDiagnostic{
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
