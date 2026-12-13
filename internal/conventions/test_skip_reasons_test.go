package conventions

import (
	"go/ast"
	"go/build/constraint"
	"go/constant"
	"go/types"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSkipsHaveReasons(t *testing.T) {
	root := repoRoot(t)
	reportSourceDiagnostics(t, testSkipViolations(repositorySources(t), testPlatforms(t, root)))
}

func testPlatforms(t *testing.T, root string) []goTarget {
	t.Helper()
	platforms, err := alternateTargets(root, goTarget{})
	if err != nil {
		t.Fatal(err)
	}
	return platforms
}

func testSkipViolations(files []sourceFile, platforms []goTarget) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		if platformSelectedTest(file, platforms) && !hasTestPlatformReason(file) {
			violations = append(violations, file.diagnostic(file.ast.Name, "platform-selected test file needs a nonempty testPlatformReason constant explaining the required OS or build constraint"))
		}

		reasonedGOOS := make(map[*ast.Ident]bool)
		reasonedSkip := make(map[*ast.Ident]bool)
		for node := range ast.Preorder(file.ast) {
			switch node := node.(type) {
			case *ast.IfStmt:
				if testBlockHasReason(file, node.Body.List) {
					recordGOOSReferences(file, node.Cond, reasonedGOOS)
				}
			case *ast.SwitchStmt:
				allBranchesHaveReasons := len(node.Body.List) > 0
				for _, stmt := range node.Body.List {
					clause := stmt.(*ast.CaseClause)
					allBranchesHaveReasons = allBranchesHaveReasons && testBlockHasReason(file, clause.Body)
					if testBlockHasReason(file, clause.Body) {
						for _, condition := range clause.List {
							recordGOOSReferences(file, condition, reasonedGOOS)
						}
					}
				}
				if allBranchesHaveReasons {
					recordGOOSReferences(file, node.Tag, reasonedGOOS)
				}
			case *ast.CallExpr:
				if ident := referencedIdent(node.Fun); ident != nil && isTestSkip(file.object(ident)) {
					reasonedSkip[ident] = hasNonemptyTestReason(file, node)
				}
			}
		}
		for node := range ast.Preorder(file.ast) {
			ident, ok := node.(*ast.Ident)
			if !ok {
				continue
			}
			object := file.object(ident)
			switch {
			case packageObject(object, "runtime", "GOOS") && !reasonedGOOS[ident]:
				violations = append(violations, file.diagnostic(ident, "uses runtime.GOOS without a reason at the branch; observe the filesystem with testutil.ObserveFS or state which OS-specific behavior the branch exercises"))
			case isTestSkip(object) && !reasonedSkip[ident]:
				violations = append(violations, file.diagnostic(ident, "skips a test without a local, nonempty reason; use testing.Skip or testing.Skipf and identify the missing test prerequisite"))
			}
		}
	}
	return violations
}

func platformSelectedTest(file sourceFile, platforms []goTarget) bool {
	name := strings.TrimSuffix(filepath.Base(file.path), "_test.go")
	for _, platform := range platforms {
		if strings.HasSuffix(name, "_"+platform.GOOS) || strings.HasSuffix(name, "_"+platform.GOOS+"_"+platform.GOARCH) {
			return true
		}
	}
	for _, group := range file.ast.Comments {
		if group.Pos() > file.ast.Package {
			break
		}
		for _, comment := range group.List {
			if constraint.IsGoBuild(comment.Text) || constraint.IsPlusBuild(comment.Text) {
				return true
			}
		}
	}
	return false
}

func hasTestPlatformReason(file sourceFile) bool {
	for _, declaration := range file.ast.Decls {
		if values, ok := declaration.(*ast.GenDecl); ok {
			for _, spec := range values.Specs {
				if value, ok := spec.(*ast.ValueSpec); ok {
					for _, name := range value.Names {
						c, ok := file.info.Defs[name].(*types.Const)
						if ok && strings.HasPrefix(name.Name, "testPlatformReason") && nonemptyReason(c.Val()) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func testBlockHasReason(file sourceFile, statements []ast.Stmt) bool {
	for _, stmt := range statements {
		expression, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := ast.Unparen(expression.X).(*ast.CallExpr)
		if !ok || !hasNonemptyTestReason(file, call) {
			continue
		}
		object := file.object(call.Fun)
		if isTestSkip(object) || testingMethod(object, "common", "Fatal") || testingMethod(object, "common", "Fatalf") ||
			testingMethod(object, "common", "Log") || testingMethod(object, "common", "Logf") {
			return true
		}
	}
	return false
}

func recordGOOSReferences(file sourceFile, condition ast.Expr, allowed map[*ast.Ident]bool) {
	if condition == nil {
		return
	}
	ast.Inspect(condition, func(node ast.Node) bool {
		if _, closure := node.(*ast.FuncLit); closure {
			return false
		}
		if ident, ok := node.(*ast.Ident); ok && packageObject(file.object(ident), "runtime", "GOOS") {
			allowed[ident] = true
		}
		return true
	})
}

func isTestSkip(object types.Object) bool {
	return testingMethod(object, "common", "Skip") || testingMethod(object, "common", "Skipf") || testingMethod(object, "common", "SkipNow")
}

var testingFormatVerb = regexp.MustCompile(`%(?:\[[0-9]+\]|[+# .0-9*-])*[a-zA-Z%]`)

func hasNonemptyTestReason(file sourceFile, call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	value := file.info.Types[call.Args[0]].Value
	if !nonemptyReason(value) {
		return false
	}
	object := file.object(call.Fun)
	if object != nil && strings.HasSuffix(object.Name(), "f") {
		reason := testingFormatVerb.ReplaceAllString(constant.StringVal(value), "")
		return strings.TrimSpace(reason) != ""
	}
	return true
}

func nonemptyReason(value constant.Value) bool {
	return value != nil && value.Kind() == constant.String && strings.TrimSpace(constant.StringVal(value)) != ""
}

func referencedIdent(expr ast.Expr) *ast.Ident {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return expr
	case *ast.SelectorExpr:
		return expr.Sel
	default:
		return nil
	}
}
