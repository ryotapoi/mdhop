package conventions

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const rewriteFilterMessage = "selects rewrite link types locally; use rewriteLinkTypes so rewrite commands agree"

var rewriteCommands = []string{"Add", "Update", "Move", "MoveDir", "Disambiguate", "Simplify", "Repair"}

func TestRewriteCommandsUseSharedLinkTypes(t *testing.T) {
	for _, violation := range rewriteLinkTypeViolations(repositorySources(t)) {
		t.Errorf("%s %s", violation.position, violation.message)
	}
}

func rewriteLinkTypeViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	found := make(map[string]bool)
	var first token.Position
	var core *types.Package
	for _, file := range files {
		if filepath.ToSlash(filepath.Dir(file.path)) != "internal/core" || strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		if !first.IsValid() {
			first = file.fset.Position(file.ast.Package)
			core = file.pkg
		}
		if !rewriteCommandSource(filepath.Base(file.path)) {
			continue
		}
		report := func(node ast.Node) {
			violations = append(violations, sourceDiagnostic{
				position: file.fset.Position(node.Pos()),
				message:  rewriteFilterMessage,
			})
		}
		for _, decl := range file.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				inspectRewriteTypeFilters(file, decl, false, report)
				continue
			}
			object := file.info.Defs[fn.Name]
			if packageObject(object, file.pkg.Path(), fn.Name.Name) {
				found[fn.Name.Name] = true
			}
			if packageObject(object, file.pkg.Path(), "isBodyPathLinkType") {
				continue
			}
			validationQuery := packageObject(object, file.pkg.Path(), "validateMovePhantomWikilinks")
			inspectRewriteTypeFilters(file, fn.Body, validationQuery, report)
		}
	}
	for _, name := range []string{"LinkType", "linkTypeSQLIn", "rewriteLinkTypes", "rewriteEntry"} {
		if core == nil || core.Scope().Lookup(name) == nil {
			violations = append(violations, sourceDiagnostic{
				position: first,
				message:  "rewrite filter inspection did not find core declaration " + name,
			})
		}
	}
	for _, command := range rewriteCommands {
		if !found[command] {
			violations = append(violations, sourceDiagnostic{
				position: first,
				message:  "rewrite filter inspection did not find entry point " + command,
			})
		}
	}
	return violations
}

func rewriteCommandSource(name string) bool {
	stem := strings.TrimSuffix(name, ".go")
	command, _, _ := strings.Cut(stem, "_")
	switch command {
	case "add", "update", "move", "disambiguate", "simplify", "repair":
		return true
	}
	return false
}

var sqlLinkTypeFilter = regexp.MustCompile(`(?i)\blink_type\s*["\x60\]]?\s*(?:(?:not\s+)?in\s*\(|[=<>])`)

func inspectRewriteTypeFilters(file sourceFile, root ast.Node, validationQuery bool, report func(ast.Node)) {
	registrationFilters := rewriteRegistrationFilters(file, root)
	ast.Inspect(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			if usesLocalLinkTypeCollection(file, n) {
				report(n)
				return false
			}
		case *ast.CompositeLit:
			if linkTypeCollection(file.info.TypeOf(n), file.pkg.Path()) && len(n.Elts) > 0 {
				report(n)
				return false
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if index, ok := ast.Unparen(lhs).(*ast.IndexExpr); ok && linkTypeCollection(file.info.TypeOf(index.X), file.pkg.Path()) {
					report(n)
					return false
				}
			}
		case *ast.BinaryExpr:
			if n.Op == token.LAND || n.Op == token.LOR {
				left := comparedLinkType(file, n.X)
				right := comparedLinkType(file, n.Y)
				if left != "" && right != "" && left != right && !sameLinkSyntax(left, right) {
					report(n)
					return false
				}
			}
		case *ast.ReturnStmt:
			if len(n.Results) == 1 && comparedLinkType(file, n.Results[0]) != "" {
				report(n)
				return false
			}
		case *ast.IfStmt:
			excludes, tracksCandidate := registrationFilters[n]
			if excludes || !tracksCandidate && onlyContinues(n.Body) && comparedLinkType(file, n.Cond) != "" {
				report(n)
				return false
			}
		case *ast.SwitchStmt:
			if linkTypeOperand(file, n.Tag) && returnsTypeMembership(n) || registrationFilters[n] {
				report(n)
				return false
			}
		}

		if expr, ok := node.(ast.Expr); ok && !validationQuery {
			value := file.info.Types[expr].Value
			if value != nil && value.Kind() == constant.String && sqlLinkTypeFilter.MatchString(constant.StringVal(value)) {
				report(expr)
				return false
			}
		}
		return true
	})
}

func testsLinkType(file sourceFile, expr ast.Expr) bool {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.BinaryExpr:
		if expr.Op == token.LAND || expr.Op == token.LOR {
			return testsLinkType(file, expr.X) || testsLinkType(file, expr.Y)
		}
	case *ast.UnaryExpr:
		return expr.Op == token.NOT && testsLinkType(file, expr.X)
	}
	return comparedLinkType(file, expr) != ""
}

func onlyContinues(body *ast.BlockStmt) bool {
	if len(body.List) != 1 {
		return false
	}
	branch, ok := body.List[0].(*ast.BranchStmt)
	return ok && branch.Tok == token.CONTINUE
}

func usesLocalLinkTypeCollection(file sourceFile, call *ast.CallExpr) bool {
	if len(call.Args) != 2 {
		return false
	}
	object := file.object(call.Fun)
	var collection ast.Expr
	switch {
	case packageObject(object, file.pkg.Path(), "linkTypeSQLIn"):
		collection = call.Args[1]
	case packageObject(object, "slices", "Contains"), packageObject(object, "slices", "Index"):
		if !linkTypeCollection(file.info.TypeOf(call.Args[0]), file.pkg.Path()) {
			return false
		}
		collection = call.Args[0]
	default:
		return false
	}
	return !packageObject(file.object(collection), file.pkg.Path(), "rewriteLinkTypes")
}

func isCoreNamedType(typ types.Type, pkg, name string) bool {
	named, ok := types.Unalias(typ).(*types.Named)
	return ok && packageObject(named.Obj(), pkg, name)
}

func linkTypeCollection(typ types.Type, pkg string) bool {
	if typ == nil {
		return false
	}
	switch collection := typ.Underlying().(type) {
	case *types.Slice:
		return isCoreNamedType(collection.Elem(), pkg, "LinkType")
	case *types.Array:
		return isCoreNamedType(collection.Elem(), pkg, "LinkType")
	case *types.Map:
		return isCoreNamedType(collection.Key(), pkg, "LinkType")
	}
	return false
}

func comparedLinkType(file sourceFile, expr ast.Expr) string {
	comparison, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return ""
	}
	for _, pair := range [][2]ast.Expr{{comparison.X, comparison.Y}, {comparison.Y, comparison.X}} {
		kind := file.info.Types[pair[1]].Value
		if kind != nil && kind.Kind() == constant.String && linkTypeOperand(file, pair[0]) {
			return constant.StringVal(kind)
		}
	}
	return ""
}

func linkTypeOperand(file sourceFile, expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	if isCoreNamedType(file.info.TypeOf(expr), file.pkg.Path(), "LinkType") {
		return true
	}
	call, ok := expr.(*ast.CallExpr)
	return ok && len(call.Args) == 1 && file.info.Types[call.Fun].IsType() &&
		isCoreNamedType(file.info.TypeOf(call.Args[0]), file.pkg.Path(), "LinkType")
}

func sameLinkSyntax(left, right string) bool {
	return left == "wikilink" && right == "frontmatter_wikilink" ||
		left == "frontmatter_wikilink" && right == "wikilink" ||
		left == "markdown" && right == "markdown_reference" ||
		left == "markdown_reference" && right == "markdown"
}

func returnsTypeMembership(stmt *ast.SwitchStmt) bool {
	for _, clause := range stmt.Body.List {
		cases := clause.(*ast.CaseClause)
		if len(cases.List) == 0 || len(cases.Body) != 1 {
			continue
		}
		result, ok := cases.Body[0].(*ast.ReturnStmt)
		if ok && len(result.Results) == 1 {
			if ident, ok := ast.Unparen(result.Results[0]).(*ast.Ident); ok && (ident.Name == "true" || ident.Name == "false") {
				return true
			}
		}
	}
	return false
}

func TestRewriteLinkTypeViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "rewrite-link-types")
	want := map[lintLocation]string{
		{"internal/core/add.go", 1, ""}:                 "did not find entry point Move",
		{"internal/core/add.go", 5, ""}:                 rewriteFilterMessage,
		{"internal/core/add.go", 6, ""}:                 rewriteFilterMessage,
		{"internal/core/move.go", 7, ""}:                rewriteFilterMessage,
		{"internal/core/move.go", 12, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 21, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 30, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 35, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 40, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 48, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 59, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 80, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 93, ""}:               rewriteFilterMessage,
		{"internal/core/move.go", 103, ""}:              rewriteFilterMessage,
		{"internal/core/move.go", 113, ""}:              rewriteFilterMessage,
		{"internal/core/move_registration.go", 7, ""}:   rewriteFilterMessage,
		{"internal/core/move_registration.go", 19, ""}:  rewriteFilterMessage,
		{"internal/core/move_registration.go", 31, ""}:  rewriteFilterMessage,
		{"internal/core/move_registration.go", 42, ""}:  rewriteFilterMessage,
		{"internal/core/move_registration.go", 52, ""}:  rewriteFilterMessage,
		{"internal/core/move_registration.go", 107, ""}: rewriteFilterMessage,
		{"internal/core/move_registration.go", 138, ""}: rewriteFilterMessage,
		{"internal/core/move_registration.go", 151, ""}: rewriteFilterMessage,
		{"internal/core/move_registration.go", 191, ""}: rewriteFilterMessage,
		{"internal/core/move_registration.go", 241, ""}: rewriteFilterMessage,
	}
	expectSourceDiagnostics(t, fixture, want, rewriteLinkTypeViolations(typedSources(t, fixture, false, "internal")))
}
