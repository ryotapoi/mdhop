package conventions

import (
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessOutputReplacementsRejectParallelTests(t *testing.T) {
	for _, violation := range processOutputViolations(repositorySources(t)) {
		t.Errorf("%s %s", violation.position, violation.message)
	}
}

func TestProcessOutputViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "process-output")
	want := map[lintLocation]string{
		{"cmd/mdhop/alias_test.go", 20, ""}:    "without reserveProcessOutput(t)",
		{"cmd/mdhop/dot_test.go", 11, ""}:      "replaces os.Stdout or os.Stderr",
		{"cmd/mdhop/external_test.go", 13, ""}: "without reserveProcessOutput(t)",
	}
	expectSourceDiagnostics(t, fixture, want, processOutputViolations(typedSources(t, fixture, true, "cmd")))
}

func processOutputViolations(files []sourceFile) []sourceDiagnostic {
	const commandDir = "cmd/mdhop"
	const reservationHelper = "reserveProcessOutput"
	var violations []sourceDiagnostic
	foundReserve := false
	for _, file := range files {
		if !strings.HasPrefix(file.path, "cmd/") {
			continue
		}
		var reserve *types.Func
		if filepath.ToSlash(filepath.Dir(file.path)) == commandDir && file.pkg.Name() == "main" {
			reserve, _ = file.pkg.Scope().Lookup(reservationHelper).(*types.Func)
			foundReserve = foundReserve || reserve != nil
		}
		for _, decl := range file.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			var replaces ast.Node
			reserves := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						v, ok := file.object(lhs).(*types.Var)
						if ok && (packageObject(v, "os", "Stdout") || packageObject(v, "os", "Stderr")) {
							replaces = n
						}
					}
				case *ast.CallExpr:
					if reserve != nil && file.object(n.Fun) == reserve {
						reserves = true
					}
				}
				return true
			})
			if replaces != nil && !reserves {
				violations = append(violations, sourceDiagnostic{
					position: file.fset.Position(replaces.Pos()),
					message:  "replaces os.Stdout or os.Stderr without " + reservationHelper + "(t); use captureStdout/captureStderr or call it so parallel tests are rejected",
				})
			}
		}
	}
	if !foundReserve {
		violations = append(violations, sourceDiagnostic{
			position: token.Position{Filename: commandDir},
			message:  "missing " + reservationHelper + " function in package main",
		})
	}
	return violations
}
