package conventions

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"regexp"
	"strings"
	"testing"
)

const missingCandidateRegistration = "CandidateSource implementation is absent from the TestResolverBackendsAgree execution table"
const sqlCaseFoldMessage = "SQL folds case: SQLite folds ASCII only. Use basenameCandidateSQL with the Go key comparison, or use the tag node_key"

func TestResolverCandidateSourcesAreCovered(t *testing.T) {
	for _, issue := range candidateSourceCoverage(repositorySources(t)) {
		t.Errorf("%s: %s", issue.position, issue.message)
	}
}

func candidateSourceCoverage(files []sourceFile) []sourceDiagnostic {
	contracts := make(map[*types.Package]*types.Interface)
	validatingSources := make(map[string]types.Type)
	var diagnostics []sourceDiagnostic
	var first token.Position
	for _, file := range files {
		if !strings.HasSuffix(file.pkg.Path(), "/internal/resolution") {
			continue
		}
		if obj := file.pkg.Scope().Lookup("CandidateSource"); obj != nil {
			if contract, ok := obj.Type().Underlying().(*types.Interface); ok {
				contracts[file.pkg] = contract
			}
		}
		for _, decl := range file.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "Validate" || fn.Recv == nil {
				continue
			}
			object := file.info.Defs[fn.Name].(*types.Func)
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok && len(call.Args) > 0 &&
					packageObject(file.object(call.Fun), file.pkg.Path(), "Resolve") {
					validatingSources[object.FullName()] = file.info.TypeOf(call.Args[0])
				}
				return true
			})
		}
	}
	registered := resolverComparisonTypes(files, validatingSources)
	found := 0
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		if !first.IsValid() {
			first = file.fset.Position(file.ast.Package)
		}
		ast.Inspect(file.ast, func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok {
				return true
			}
			obj := file.info.Defs[spec.Name]
			if obj == nil || spec.Assign.IsValid() {
				return false
			}
			typ := obj.Type()
			if types.IsInterface(typ) {
				return false
			}
			for _, contract := range contracts {
				pointer := types.NewPointer(typ)
				if types.Implements(typ, contract) || types.Implements(pointer, contract) {
					found++
					if !(registered[types.TypeString(typ, packagePath)] || registered[types.TypeString(pointer, packagePath)]) {
						diagnostics = append(diagnostics, sourceDiagnostic{
							position: file.fset.Position(spec.Pos()),
							message:  missingCandidateRegistration + " (" + types.TypeString(typ, packagePath) + ")",
						})
					}
					break
				}
			}
			return false
		})
	}
	if found == 0 || len(registered) == 0 {
		diagnostics = append(diagnostics, sourceDiagnostic{position: first, message: "resolver coverage must find CandidateSource implementations and executed comparison rows"})
	}
	return diagnostics
}

func resolverComparisonTypes(files []sourceFile, validatingSources map[string]types.Type) map[string]bool {
	registered := make(map[string]bool)
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") || !strings.HasSuffix(file.pkg.Path(), "/internal/core") {
			continue
		}
		for _, decl := range file.ast.Decls {
			test, ok := decl.(*ast.FuncDecl)
			if !ok || !packageObject(file.info.Defs[test.Name], file.pkg.Path(), "TestResolverBackendsAgree") {
				continue
			}
			ast.Inspect(test.Body, func(node ast.Node) bool {
				loop, ok := node.(*ast.RangeStmt)
				if !ok {
					return true
				}
				table, ok := loop.X.(*ast.CompositeLit)
				value, named := loop.Value.(*ast.Ident)
				if !ok || !named || !executesResolverComparison(file, loop.Body, file.info.Defs[value]) {
					return true
				}
				for _, row := range table.Elts {
					if source := resolverComparisonType(file, row, validatingSources); source != nil {
						registered[types.TypeString(source, packagePath)] = true
					}
				}
				return true
			})
		}
	}
	return registered
}

func executesResolverComparison(file sourceFile, body *ast.BlockStmt, variable types.Object) bool {
	called := false
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok {
			if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "resolve" && file.object(selector.X) == variable {
				called = true
			}
		}
		return !called
	})
	return called
}

func resolverComparisonType(file sourceFile, row ast.Expr, validatingSources map[string]types.Type) types.Type {
	call, ok := row.(*ast.CallExpr)
	if !ok || len(call.Args) < 2 {
		return nil
	}
	fn := file.object(call.Fun)
	switch {
	case packageObject(fn, file.pkg.Path(), "compareCandidateSource"):
		return file.info.TypeOf(call.Args[1])
	case packageObject(fn, file.pkg.Path(), "compareValidatedMap"):
		if validate, ok := file.object(call.Args[1]).(*types.Func); ok {
			return validatingSources[validate.FullName()]
		}
	}
	return nil
}

func packagePath(pkg *types.Package) string { return pkg.Path() }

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

func TestResolutionViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "resolution")
	files := typedSources(t, fixture, true, "internal")
	expectSourceDiagnostics(t, fixture, map[lintLocation]string{
		{"internal/core/source.go", 11, ""}: missingCandidateRegistration,
	}, candidateSourceCoverage(files))
	expectSourceDiagnostics(t, fixture, map[lintLocation]string{
		{"internal/core/source.go", 16, ""}: sqlCaseFoldMessage,
		{"internal/core/source.go", 18, ""}: sqlCaseFoldMessage,
	}, sqlCaseFoldViolations(files))
	expectSourceDiagnostics(t, fixture, map[lintLocation]string{
		{"internal/resolution/source.go", 3, ""}: impureLinkPackage,
	}, impureLinkPackageImports(files))
}

const impureLinkPackage = "link parsing and candidate selection must not read or change the index or vault"

func TestLinkSemanticsPackagesStayPure(t *testing.T) {
	for _, issue := range impureLinkPackageImports(repositorySources(t)) {
		t.Errorf("%s: %s", issue.position, issue.message)
	}
}

func impureLinkPackageImports(files []sourceFile) []sourceDiagnostic {
	var diagnostics []sourceDiagnostic
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		pkg, _, ok := strings.Cut(file.pkg.Path(), "/internal/")
		if !ok || !(strings.HasSuffix(file.pkg.Path(), "/internal/resolution") || strings.HasSuffix(file.pkg.Path(), "/internal/linkparse")) {
			continue
		}
		for _, decl := range file.ast.Imports {
			name, _ := file.info.Implicits[decl].(*types.PkgName)
			if decl.Name != nil {
				name, _ = file.info.Defs[decl.Name].(*types.PkgName)
			}
			if name == nil {
				continue
			}
			path := name.Imported().Path()
			switch path {
			case "database/sql", "os", "io/fs", "modernc.org/sqlite",
				pkg + "/internal/disk", pkg + "/internal/indexfs", pkg + "/internal/core", pkg + "/internal/mutation":
				diagnostics = append(diagnostics, sourceDiagnostic{position: file.fset.Position(decl.Pos()), message: impureLinkPackage})
			}
		}
	}
	return diagnostics
}
