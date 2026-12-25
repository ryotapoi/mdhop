package conventions

import (
	"go/ast"
	"go/types"
	"strings"
	"testing"
)

const corePackage = mdhopPackage + "/internal/core"

func unwrapInstantiation(expression ast.Expr) ast.Expr {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.IndexExpr:
		return expression.X
	case *ast.IndexListExpr:
		return expression.X
	default:
		return expression
	}
}

func mutationTestOperation(object types.Object) bool {
	function, ok := object.(*types.Func)
	if !ok || function.Pkg() == nil || function.Pkg().Path() != corePackage {
		return false
	}
	if function.Signature().Recv() != nil {
		switch methodReceiverName(function) {
		case "IndexOperations":
		case "SetOperation":
			return function.Name() == "Set"
		default:
			return false
		}
	}
	switch function.Name() {
	case "Add", "Move", "MoveDir", "MoveTemplate", "Delete", "Update", "Disambiguate", "Set":
		return true
	default:
		return false
	}
}

func TestMutationTestsUseRunMutation(t *testing.T) {
	files := repositorySources(t)
	for _, violation := range mutationTestViolations(files) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}

func mutationTestViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		report := func(node ast.Node, message string) {
			violations = append(violations, sourceDiagnostic{file.fset.Position(node.Pos()), message, "mutation-stages"})
		}
		allowed := make(map[*ast.Ident]bool)
		for _, decl := range file.ast.Decls {
			wrapper, ok := decl.(*ast.FuncDecl)
			if !ok || !mutationTestOperation(file.info.Defs[wrapper.Name]) {
				continue
			}
			for node := range ast.Preorder(wrapper.Body) {
				if ref, ok := node.(*ast.Ident); ok && ref.Name == wrapper.Name.Name {
					allowed[ref] = true
				}
			}
		}
		for node := range ast.Preorder(file.ast) {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				continue
			}
			object := file.object(unwrapInstantiation(call.Fun))
			var callback ast.Expr
			switch {
			case packageObject(object, corePackage, "runMutation") && len(call.Args) >= 4:
				callback = call.Args[3]
			case packageObject(object, corePackage, "runMutationWithoutOracle") && len(call.Args) == 3:
				if reason, ok := ast.Unparen(call.Args[1]).(*ast.BasicLit); !ok || reason.Value == `""` {
					report(call, "a mutation test exception requires an inline reason")
				}
				callback = call.Args[2]
			}
			body, ok := ast.Unparen(callback).(*ast.FuncLit)
			if !ok {
				continue
			}
			for item := range ast.Preorder(body.Body) {
				invocation, ok := item.(*ast.CallExpr)
				if ok {
					allowed[selectorIdentifier(ast.Unparen(invocation.Fun))] = true
				}
			}
		}
		for node := range ast.Preorder(file.ast) {
			if ref, ok := node.(*ast.Ident); ok && mutationTestOperation(file.info.Uses[ref]) && !allowed[ref] {
				report(ref, "public mutation reference is outside runMutation")
			}
		}
	}
	return violations
}
