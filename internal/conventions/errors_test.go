package conventions

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

func TestQuotedErrorValuesUseDiagnosticErrorf(t *testing.T) {
	for _, file := range productionFiles(t, "cmd", "internal") {
		if strings.HasPrefix(file.path, "internal/diagnostic/") {
			continue
		}
		fmtName, ok := file.localName("fmt")
		if !ok {
			continue
		}
		ast.Inspect(file.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Errorf" {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != fmtName {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if format, err := strconv.Unquote(lit.Value); err == nil && strings.Contains(format, "%q") {
				t.Errorf("%s: fmt.Errorf with %%q is escaped twice by the CLI error renderer; use diagnostic.Errorf", file.position(call))
			}
			return true
		})
	}
}
