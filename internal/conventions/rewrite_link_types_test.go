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
			if packageObject(object, file.pkg.Path(), fn.Name.Name) || methodReceiverName(object) == "IndexOperations" {
				found[fn.Name.Name] = true
			}
			validationQuery := packageObject(object, file.pkg.Path(), "validateMovePhantomWikilinks")
			inspectRewriteTypeFilters(file, fn.Body, validationQuery, report)
		}
	}
	if core == nil || core.Scope().Lookup("rewriteLinkTypes") == nil {
		violations = append(violations, sourceDiagnostic{
			position: first,
			message:  "rewrite filter inspection did not find core declaration rewriteLinkTypes",
		})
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
	ast.Inspect(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			if usesLocalLinkTypeCollection(file, n, validationQuery) {
				report(n)
				return false
			}
		case *ast.CompositeLit:
			if linkTypeCollection(file.info.TypeOf(n)) && len(n.Elts) > 0 {
				report(n)
				return false
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if index, ok := ast.Unparen(lhs).(*ast.IndexExpr); ok && linkTypeCollection(file.info.TypeOf(index.X)) {
					report(n)
					return false
				}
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

func usesLocalLinkTypeCollection(file sourceFile, call *ast.CallExpr, validationQuery bool) bool {
	if len(call.Args) != 2 {
		return false
	}
	indexDBPackage := strings.TrimSuffix(file.pkg.Path(), "/internal/core") + "/internal/indexdb"
	if !packageObject(file.object(call.Fun), indexDBPackage, "LinkTypeIn") {
		return false
	}
	collection := call.Args[1]
	return !packageObject(file.object(collection), file.pkg.Path(), "rewriteLinkTypes") &&
		!(validationQuery && packageObject(file.object(collection), file.pkg.Path(), "wikiLinkTypes"))
}

func linkTypeCollection(typ types.Type) bool {
	if typ == nil {
		return false
	}
	switch collection := typ.Underlying().(type) {
	case *types.Slice:
		return isLinkModelType(collection.Elem(), "LinkType")
	case *types.Array:
		return isLinkModelType(collection.Elem(), "LinkType")
	}
	return false
}
