package conventions

import (
	"go/ast"
	"go/constant"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

const sqlCaseFoldMessage = "SQL folds case: SQLite folds ASCII only. Use basenameCandidateSQL with the Go key comparison, or use the tag node_key"

var sqlCaseFold = regexp.MustCompile(`(?i)\b(?:LOWER|UPPER)\s*\(|\bCOLLATE\s+NOCASE\b`)

func TestSQLCaseFoldingPreservesUnicodeCandidates(t *testing.T) {
	for _, issue := range sqlCaseFoldViolations(repositorySources(t)) {
		t.Errorf("%s: %s", issue.position, issue.message)
	}
}

func sqlCaseFoldViolations(files []sourceFile) []sourceDiagnostic {
	var diagnostics []sourceDiagnostic
	prefilter := false
	var first token.Position
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		if !first.IsValid() {
			first = file.fset.Position(file.ast.Package)
		}
		ast.PreorderStack(file.ast, nil, func(node ast.Node, stack []ast.Node) bool {
			expr, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			switch expr.(type) {
			case *ast.BasicLit, *ast.BinaryExpr:
			default:
				return true
			}
			value := file.info.Types[expr].Value
			if value == nil || value.Kind() != constant.String || !sqlCaseFold.MatchString(constant.StringVal(value)) {
				return true
			}
			if len(stack) > 0 {
				if spec, ok := stack[len(stack)-1].(*ast.ValueSpec); ok && len(spec.Names) == 1 &&
					strings.HasSuffix(file.pkg.Path(), "/internal/core") && packageObject(file.info.Defs[spec.Names[0]], file.pkg.Path(), "basenameCandidateSQL") &&
					strings.Contains(constant.StringVal(value), "GLOB") && strings.Contains(constant.StringVal(value), "instr") {
					prefilter = true
					return false
				}
			}
			diagnostics = append(diagnostics, sourceDiagnostic{position: file.fset.Position(expr.Pos()), message: sqlCaseFoldMessage})
			return false
		})
	}
	if !prefilter {
		diagnostics = append(diagnostics, sourceDiagnostic{position: first, message: "SQL case folding inspection did not find basenameCandidateSQL"})
	}
	return diagnostics
}
