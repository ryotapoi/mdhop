package conventions

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormattersTakeTextErrorWriter(t *testing.T) {
	for _, violation := range textFormatterWriterViolations(repositorySources(t)) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}

func inspectCLIOutputFunctions(files []sourceFile, inspect func(sourceFile, *ast.FuncDecl, func(ast.Node, string))) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		name := filepath.Base(file.path)
		if filepath.ToSlash(filepath.Dir(file.path)) != "cmd/mdhop" ||
			strings.HasSuffix(name, "_test.go") {
			continue
		}
		report := func(node ast.Node, message string) {
			violations = append(violations, sourceDiagnostic{position: file.fset.Position(node.Pos()), message: message})
		}
		for _, decl := range file.ast.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				inspect(file, fn, report)
			}
		}
	}
	return violations
}

func textFormatterWriterViolations(files []sourceFile) []sourceDiagnostic {
	found := 0
	violations := inspectCLIOutputFunctions(files, func(file sourceFile, fn *ast.FuncDecl, report func(ast.Node, string)) {
		name := fn.Name.Name
		if name != "printGraphDot" && !(strings.HasSuffix(name, "Text") &&
			(strings.HasPrefix(name, "print") || strings.HasPrefix(name, "write"))) {
			return
		}
		found++
		params := file.info.Defs[fn.Name].Type().(*types.Signature).Params()
		writer := file.pkg.Scope().Lookup("textErrorWriter")
		if writer == nil || params.Len() == 0 || !types.Identical(params.At(0).Type(), types.NewPointer(writer.Type())) {
			report(fn.Name, fmt.Sprintf("%s must take *textErrorWriter as its first parameter so it retains the first failed or short write", name))
		}
	})
	if found == 0 {
		violations = append(violations, sourceDiagnostic{position: token.Position{Filename: "cmd/mdhop"}, message: "text formatter inspection did not find any text formatters in cmd/mdhop"})
	}
	return violations
}
