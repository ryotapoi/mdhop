package conventions

import (
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
	"testing"
)

func TestQuotedErrorValuesUseDiagnosticErrorf(t *testing.T) {
	for _, violation := range quotedErrorViolations(repositorySources(t)) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}

func TestQuotedErrorViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "quoted-errors")
	want := map[lintLocation]string{
		{"alias.go", 6, ""}:  "fmt.Errorf with %q is escaped twice",
		{"alias.go", 20, ""}: "fmt.Errorf with %q is escaped twice",
		{"dot.go", 6, ""}:    "use diagnostic.Errorf",
	}
	expectSourceDiagnostics(t, fixture, want, quotedErrorViolations(typedSources(t, fixture, false, ".")))
}

func quotedErrorViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") || strings.HasPrefix(file.path, "internal/diagnostic/") {
			continue
		}
		ast.Inspect(file.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			fn, ok := file.object(call.Fun).(*types.Func)
			if !ok || !packageObject(fn, "fmt", "Errorf") {
				return true
			}
			format := file.info.Types[call.Args[0]].Value
			if format != nil && format.Kind() == constant.String && hasQuotedFormatVerb(constant.StringVal(format)) {
				violations = append(violations, sourceDiagnostic{
					position: file.fset.Position(call.Pos()),
					message:  "fmt.Errorf with %q is escaped twice by the CLI error renderer; use diagnostic.Errorf",
				})
			}
			return true
		})
	}
	return violations
}

func hasQuotedFormatVerb(format string) bool {
	for {
		_, afterPercent, found := strings.Cut(format, "%")
		if !found {
			return false
		}
		if strings.HasPrefix(afterPercent, "q") {
			return true
		}
		format = strings.TrimPrefix(afterPercent, "%")
	}
}
