package conventions

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const indexDBPath = "internal/indexdb"
const indexDBImportRule = "SQLite connections belong to internal/indexdb"
const indexDBEnumRule = "derive SQL values from their Go definitions"
const indexDBSetRule = "place SQL IN lists in internal/indexdb/sqlfrag.go"

func TestOnlyIndexDBImportsSQL(t *testing.T) {
	for _, violation := range indexDBImportViolations(syntaxFiles(t, repoRoot(t), "cmd", "internal")) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
	fixture := violationFixtureRoot(t, "indexdb")
	expectSourceDiagnostics(t, fixture, map[lintLocation]string{
		{"cmd/command.go", 3, "indexdb"}:           indexDBImportRule,
		{"internal/core/literal.go", 4, "indexdb"}: indexDBImportRule,
		{"internal/core/literal.go", 5, "indexdb"}: indexDBImportRule,
	}, indexDBImportViolations(syntaxFiles(t, fixture, "cmd", "internal")))
}

func indexDBImportViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if path.Dir(file.path) == indexDBPath || strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		for _, spec := range file.ast.Imports {
			name, _ := strconv.Unquote(spec.Path.Value)
			if name == "database/sql" || name == "modernc.org/sqlite" || strings.HasPrefix(name, "modernc.org/sqlite/") {
				violations = append(violations, sourceDiagnostic{file.fset.Position(spec.Pos()), indexDBImportRule + ": " + name, "indexdb"})
			}
		}
	}
	return violations
}

func TestNoEnumLiteralsInStrings(t *testing.T) {
	values := indexEnumValues(repositorySources(t))
	for _, violation := range sqlLiteralViolations(syntaxFiles(t, repoRoot(t), "internal"), values) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
	fixture := violationFixtureRoot(t, "indexdb")
	expectSourceDiagnostics(t, fixture, map[lintLocation]string{
		{"internal/core/literal.go", 8, "indexdb"}:    indexDBEnumRule,
		{"internal/core/literal.go", 9, "indexdb"}:    indexDBSetRule,
		{"internal/indexdb/reader.go", 3, "indexdb"}:  indexDBEnumRule,
		{"internal/indexdb/sqlfrag.go", 4, "indexdb"}: indexDBEnumRule,
	}, sqlLiteralViolations(syntaxFiles(t, fixture, "internal"), values))
}

func indexEnumValues(files []sourceFile) map[string]bool {
	values := make(map[string]bool)
	for _, kind := range linkmodel.All() {
		values[kind.String()] = true
	}
	for _, file := range files {
		if file.pkg.Path() != corePackage && file.pkg.Path() != mdhopPackage+"/internal/linkmodel" {
			continue
		}
		scope := file.pkg.Scope()
		for _, name := range scope.Names() {
			c, ok := scope.Lookup(name).(*types.Const)
			if !ok || c.Val().Kind() != constant.String {
				continue
			}
			kind, ok := c.Type().(*types.Named)
			if !ok {
				continue
			}
			switch kind.Obj().Name() {
			case "NodeType", "WikilinkMode", "MetaTypeName":
				values[constant.StringVal(c.Val())] = true
			}
		}
	}
	return values
}

var inListText = regexp.MustCompile(`(?i)\bin\s*\(`)
var quotedWord = regexp.MustCompile(`'([a-zA-Z_][a-zA-Z0-9_]*)'`)

func sqlLiteralViolations(files []sourceFile, enumValues map[string]bool) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if dir := path.Dir(file.path); (dir != "internal/core" && dir != indexDBPath) || strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		for node := range ast.Preorder(file.ast) {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				continue
			}
			value, _ := strconv.Unquote(literal.Value)
			position := file.fset.Position(literal.Pos())
			if file.path != indexDBPath+"/sqlfrag.go" && inListText.MatchString(value) {
				violations = append(violations, sourceDiagnostic{position, indexDBSetRule, "indexdb"})
			}
			for _, match := range quotedWord.FindAllStringSubmatch(value, -1) {
				if enumValues[match[1]] {
					violations = append(violations, sourceDiagnostic{position, indexDBEnumRule + ": " + match[0], "indexdb"})
					break
				}
			}
		}
	}
	return violations
}
