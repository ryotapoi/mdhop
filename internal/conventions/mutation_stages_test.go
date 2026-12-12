package conventions

import (
	"go/ast"
	"go/types"
	"strings"
	"testing"
)

const corePackage = mdhopPackage + "/internal/core"
const mutationPackage = mdhopPackage + "/internal/mutation"

func TestMutationStages(t *testing.T) {
	files := repositorySources(t)
	required := map[string]string{
		"internal/core/build.go":          "confirmedBuildInputs",
		"internal/core/index_mutation.go": "WithIndexMutation",
		"internal/mutation/session.go":    "Session",
	}
	for _, file := range files {
		if symbol, expected := required[file.path]; expected && file.pkg.Scope().Lookup(symbol) != nil {
			delete(required, file.path)
		}
	}
	if len(required) != 0 {
		t.Errorf("mutation stage owners are missing: %v", required)
	}
	for _, violation := range mutationStageViolations(files) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}

func mutationStageViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		add := func(node ast.Node, message string) {
			violations = append(violations, sourceDiagnostic{file.fset.Position(node.Pos()), message, "mutation-stages"})
		}
		for node := range ast.Preorder(file.ast) {
			id, ok := node.(*ast.Ident)
			if !ok {
				continue
			}
			object := file.info.Uses[id]
			if file.path != "internal/core/build.go" && packageObject(object, corePackage, "confirmedBuildInputs") {
				add(id, "confirmedBuildInputs may only be named by build.go")
			}
		}
		if strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		configAlias := file.referencesFollowingAssignments(func(object types.Object) bool {
			return packageObject(object, corePackage, "LoadConfig") || packageObject(object, corePackage, "LoadVaultConfig")
		})
		sessionAlias := file.referencesFollowingAssignments(func(object types.Object) bool {
			return packageObject(object, corePackage, "WithIndexMutation") ||
				packageObject(object, corePackage, "WithSetMutation") ||
				packageObject(object, mutationPackage, "WithIndexMutation")
		})
		for node := range ast.Preorder(file.ast) {
			call, ok := node.(*ast.CallExpr)
			if !ok || !sessionAlias(file.object(unwrapInstantiation(call.Fun))) || len(call.Args) == 0 {
				continue
			}
			callback, ok := ast.Unparen(call.Args[len(call.Args)-1]).(*ast.FuncLit)
			switch {
			case !ok:
				add(call, "use an inline callback for the mutation configuration snapshot")
			case file.hasReference(callback.Body, configAlias):
				add(callback, "use the configuration snapshot inside the index mutation")
			}
		}
	}
	return violations
}

func (file sourceFile) hasReference(node ast.Node, matches func(types.Object) bool) bool {
	for child := range ast.Preorder(node) {
		if id, ok := child.(*ast.Ident); ok && matches(file.info.Uses[id]) {
			return true
		}
	}
	return false
}

func (file sourceFile) referencesFollowingAssignments(matches func(types.Object) bool) func(types.Object) bool {
	aliases := make(map[types.Object]bool)
	isAlias := func(obj types.Object) bool { return aliases[obj] || matches(obj) }
	count := -1
	for count != len(aliases) {
		count = len(aliases)
		record := func(id *ast.Ident, expression ast.Expr) {
			object := file.info.ObjectOf(id)
			if object != nil && !isAlias(object) && file.hasReference(expression, isAlias) {
				aliases[object] = true
			}
		}
		for node := range ast.Preorder(file.ast) {
			switch n := node.(type) {
			case *ast.ValueSpec:
				for i, expression := range n.Values {
					record(n.Names[i], expression)
				}
			case *ast.AssignStmt:
				if len(n.Lhs) != len(n.Rhs) {
					continue
				}
				for i, lhs := range n.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						record(id, n.Rhs[i])
					}
				}
			}
		}
	}
	return isAlias
}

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

func TestMutationStageViolationsForFixtures(t *testing.T) {
	root := violationFixtureRoot(t, "mutation-stages")
	violations := mutationStageViolations(typedSources(t, root, false, "internal", "cmd"))
	assertMutationViolations(t, violations, "confirmedBuildInputs", 4)
	assertMutationViolations(t, violations, "configuration snapshot", 2)
}

func assertMutationViolations(t *testing.T, violations []sourceDiagnostic, fragment string, want int) {
	t.Helper()
	count := 0
	for _, violation := range violations {
		if strings.Contains(violation.message, fragment) {
			count++
		}
	}
	if count != want {
		t.Errorf("%q: got %d violations, want %d (%v)", fragment, count, want, violations)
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

func TestMutationOracleViolationsForFixtures(t *testing.T) {
	root := violationFixtureRoot(t, "mutation-stages")
	violations := mutationTestViolations(typedSources(t, root, true, "internal", "cmd"))
	assertMutationViolations(t, violations, "outside runMutation", 4)
	assertMutationViolations(t, violations, "inline reason", 1)
}

func TestMutationCapabilityViolationsForFixtures(t *testing.T) {
	root := violationFixtureRoot(t, "mutation-stages")
	violations := filesystemViolations(typedSources(t, root, false, "internal", "cmd"))
	for _, rule := range []struct {
		file    string
		symbols []string
	}{
		{"scan_rewrite.go", []string{"WithScan", "ScanSession.Prepare", "ScanSession.Input", "ScanSession.Rewrite", "ScanSession.Execute"}},
		{"index_mutation.go", []string{"WithIndexMutation", "Session.Config"}},
		{"mutation_plan.go", []string{"NewPlan", "Session.Prepare", "Session.Execute"}},
		{"build_incremental.go", []string{"BeginBuildWriter", "RecoveringIndexWriter.Close", "RecoveringIndexWriter.Interruption", "RecoveringIndexWriter.ClearInterruption"}},
		{"migrate.go", []string{"BeginMigrateWriter", "MigrationWriter.Close", "MigrationWriter.ClearInterruption", "MigrationWriter.WriteConfig", "MigrationWriter.RollbackConfig", "MigrationWriter.CleanupLegacy"}},
	} {
		for _, symbol := range rule.symbols {
			assertMutationViolations(t, violations, "mutation."+symbol+" belongs to "+rule.file, 1)
		}
	}
	assertMutationViolations(t, violations, "link meaning guard", 1)
	assertMutationViolations(t, violations, "CleanupEmptyDirs belongs", 1)
}
