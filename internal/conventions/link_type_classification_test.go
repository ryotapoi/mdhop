package conventions

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

const linkTypeStringMessage = "compares LinkType.String(); classify links with a linkmodel trait"
const linkTypeSyntaxMessage = "compares linkmodel.Syntax outside link spelling; classify links with a linkmodel trait"

func TestLinkTypesAreClassifiedByTraits(t *testing.T) {
	for _, violation := range linkTypeClassificationViolations(repositorySources(t)) {
		t.Errorf("%s %s", violation.position, violation.message)
	}
}

func linkTypeClassificationViolations(files []sourceFile) []sourceDiagnostic {
	allowed := map[string]bool{"rewriteRawLink": false, "parseRelativeLink": false}
	var violations []sourceDiagnostic
	var first token.Position
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") || strings.HasSuffix(file.pkg.Path(), "/internal/linkmodel") {
			continue
		}
		if !first.IsValid() {
			first = file.fset.Position(file.ast.Package)
		}
		aliases := linkTypeValueAliases(file)
		for _, decl := range file.ast.Decls {
			syntaxAllowed := false
			if fn, ok := decl.(*ast.FuncDecl); ok && strings.HasSuffix(file.pkg.Path(), "/internal/core") &&
				packageObject(file.info.Defs[fn.Name], file.pkg.Path(), fn.Name.Name) {
				if _, found := allowed[fn.Name.Name]; found {
					allowed[fn.Name.Name] = true
					syntaxAllowed = true
				}
			}
			ast.Inspect(decl, func(node ast.Node) bool {
				expressions := classificationOperands(node)
				for _, expr := range expressions {
					var message string
					switch {
					case producesLinkTypeString(file, expr, aliases):
						message = linkTypeStringMessage
					case !syntaxAllowed && (isLinkModelType(file.info.TypeOf(expr), "Syntax") ||
						linkTypeRepresentation(file, expr, aliases) == "Syntax"):
						message = linkTypeSyntaxMessage
					}
					if message != "" {
						violations = append(violations, sourceDiagnostic{position: file.fset.Position(node.Pos()), message: message})
						break
					}
				}
				return true
			})
		}
	}
	for name, found := range allowed {
		if !found {
			violations = append(violations, sourceDiagnostic{position: first, message: "link spelling inspection did not find core declaration " + name})
		}
	}
	return violations
}

func classificationOperands(node ast.Node) []ast.Expr {
	switch n := node.(type) {
	case *ast.BinaryExpr:
		switch n.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return []ast.Expr{n.X, n.Y}
		}
	case *ast.SwitchStmt:
		if n.Tag != nil {
			return []ast.Expr{n.Tag}
		}
	case *ast.CaseClause:
		return n.List
	}
	return nil
}

func isLinkModelType(typ types.Type, name string) bool {
	named, ok := types.Unalias(typ).(*types.Named)
	return ok && named.Obj().Name() == name && strings.HasSuffix(named.Obj().Pkg().Path(), "/internal/linkmodel")
}

func producesLinkTypeString(file sourceFile, expr ast.Expr, aliases map[types.Object]string) bool {
	return linkTypeRepresentation(file, expr, aliases) == "String"
}

func linkTypeRepresentation(file sourceFile, expr ast.Expr, aliases map[types.Object]string) string {
	if call, ok := ast.Unparen(expr).(*ast.CallExpr); ok {
		if len(call.Args) == 1 && file.info.Types[call.Fun].IsType() {
			return linkTypeRepresentation(file, call.Args[0], aliases)
		}
		if fn, ok := file.object(call.Fun).(*types.Func); ok && (fn.Name() == "String" || fn.Name() == "Syntax") {
			if recv := fn.Signature().Recv(); recv != nil && isLinkModelType(recv.Type(), "LinkType") {
				return fn.Name()
			}
		}
	}
	return aliases[file.object(expr)]
}

func linkTypeValueAliases(file sourceFile) map[types.Object]string {
	aliases := make(map[types.Object]string)
	for changed := true; changed; {
		changed = false
		bind := func(lhs ast.Expr, rhs ast.Expr) {
			id, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok {
				return
			}
			object := file.info.ObjectOf(id)
			representation := linkTypeRepresentation(file, rhs, aliases)
			if object != nil && representation != "" && aliases[object] == "" {
				aliases[object] = representation
				changed = true
			}
		}
		ast.Inspect(file.ast, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i, lhs := range n.Lhs {
						bind(lhs, n.Rhs[i])
					}
				}
			case *ast.ValueSpec:
				for i, value := range n.Values {
					bind(n.Names[i], value)
				}
			}
			return true
		})
	}
	return aliases
}

func TestLinkTypeClassificationViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "link-type-classification")
	want := map[lintLocation]string{
		{"internal/core/links.go", 1, ""}:  "did not find core declaration parseRelativeLink",
		{"internal/core/links.go", 8, ""}:  linkTypeStringMessage,
		{"internal/core/links.go", 13, ""}: linkTypeStringMessage,
		{"internal/core/links.go", 20, ""}: linkTypeStringMessage,
		{"internal/core/links.go", 26, ""}: linkTypeSyntaxMessage,
		{"internal/core/links.go", 30, ""}: linkTypeSyntaxMessage,
	}
	expectSourceDiagnostics(t, fixture, want, linkTypeClassificationViolations(typedSources(t, fixture, false, "internal")))
}
