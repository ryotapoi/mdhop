package conventions

import (
	"go/ast"
	"go/token"
	"strings"
	"testing"
)

func TestProcessOutputReplacementsRejectParallelTests(t *testing.T) {
	reportSourceDiagnostics(t, processOutputViolations(repositorySources(t)))
}

func processOutputViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") && !strings.HasPrefix(file.path, "internal/testutil/") {
			continue
		}
		if file.path == "internal/testutil/process.go" && file.pkg.Path() == testutilPackage {
			continue
		}
		check := func(expr ast.Expr) {
			if object := file.object(expr); packageObject(object, "os", "Stdout") || packageObject(object, "os", "Stderr") {
				violations = append(violations, file.diagnostic(expr, "replaces or takes the address of os."+object.Name()+"; use testutil.CaptureProcessOutput or testutil.WithProcessOutput to reject parallel tests and restore the stream"))
			}
		}
		for node := range ast.Preorder(file.ast) {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, left := range node.Lhs {
					check(left)
				}
			case *ast.RangeStmt:
				check(node.Key)
				check(node.Value)
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					check(node.X)
				}
			}
		}
	}
	return violations
}
