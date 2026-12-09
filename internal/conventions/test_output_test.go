package conventions

import (
	"go/ast"
	"testing"
)

func TestProcessOutputReplacementsRejectParallelTests(t *testing.T) {
	for _, file := range goFiles(t, "cmd", true) {
		osName, ok := file.localName("os")
		if !ok {
			continue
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
						if sel, ok := lhs.(*ast.SelectorExpr); ok {
							if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == osName && (sel.Sel.Name == "Stdout" || sel.Sel.Name == "Stderr") {
								replaces = n
							}
						}
					}
				case *ast.CallExpr:
					if ident, ok := n.Fun.(*ast.Ident); ok && ident.Name == "reserveProcessOutput" {
						reserves = true
					}
				}
				return true
			})
			if replaces != nil && !reserves {
				t.Errorf("%s replaces os.Stdout or os.Stderr without reserveProcessOutput(t); use captureStdout/captureStderr or call it so parallel tests are rejected", file.position(replaces))
			}
		}
	}
}
