package conventions

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestJSONResultSlicesAreTyped(t *testing.T) {
	reportSourceDiagnostics(t, jsonResultSliceViolations(repositorySources(t)))
}

func TestFormattersTakeTextErrorWriter(t *testing.T) {
	reportSourceDiagnostics(t, textFormatterWriterViolations(repositorySources(t)))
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

func jsonResultSliceViolations(files []sourceFile) []sourceDiagnostic {
	found := 0
	violations := inspectCLIOutputFunctions(files, func(file sourceFile, fn *ast.FuncDecl, report func(ast.Node, string)) {
		if !strings.HasPrefix(filepath.Base(file.path), "format") {
			return
		}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || !packageObject(file.object(call.Fun), file.pkg.Path(), "encodeJSON") {
				return true
			}
			found++
			payload := call.Args[1]
			checkJSONResultType(file.pkg, file.info.TypeOf(payload), fn.Name.Name, func(path, message string) {
				report(payload, path+" "+message)
			}, nil)
			return true
		})
	})
	if found == 0 {
		violations = append(violations, sourceDiagnostic{position: token.Position{Filename: "cmd/mdhop"}, message: "JSON formatter inspection did not find any encodeJSON payloads in format*.go"})
	}
	return violations
}

func checkJSONResultType(pkg *types.Package, typ types.Type, path string, report func(string, string), ancestors []types.Type) {
	if slices.ContainsFunc(ancestors, func(ancestor types.Type) bool { return types.Identical(ancestor, typ) }) {
		return
	}
	ancestors = append(ancestors, typ)
	visit := func(next types.Type, nextPath string) {
		checkJSONResultType(pkg, next, nextPath, report, ancestors)
	}
	if named, ok := types.Unalias(typ).(*types.Named); ok && named.TypeArgs().Len() == 1 &&
		(packageObject(named.Obj(), pkg.Path(), "jsonList") || packageObject(named.Obj(), pkg.Path(), "optional") ||
			packageObject(named.Obj(), pkg.Path(), "selection")) {
		visit(named.TypeArgs().At(0), path)
		return
	}
	switch shape := typ.Underlying().(type) {
	case *types.Pointer:
		visit(shape.Elem(), path)
	case *types.Map:
		visit(shape.Elem(), path+"[*]")
	case *types.Array:
		visit(shape.Elem(), path+"[]")
	case *types.Slice:
		report(path, "is a plain slice in a JSON result: use jsonList[T] for an array or selection[T] for a requested array")
		visit(shape.Elem(), path+"[]")
	case *types.Struct:
		for i := range shape.NumFields() {
			field := shape.Field(i)
			if reflect.StructTag(shape.Tag(i)).Get("json") == "-" || !field.Exported() && !embeddedJSONStruct(field) {
				continue
			}
			visit(field.Type(), path+"."+field.Name())
		}
	case *types.Interface:
		report(path, "must expose a concrete JSON result type")
	}
}

func embeddedJSONStruct(field *types.Var) bool {
	if !field.Embedded() {
		return false
	}
	shape := field.Type().Underlying()
	if pointer, ok := shape.(*types.Pointer); ok {
		shape = pointer.Elem().Underlying()
	}
	_, ok := shape.(*types.Struct)
	return ok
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

func TestFormatterConventionFixtures(t *testing.T) {
	root := filepath.Join(repoRoot(t), "internal", "conventions", "testdata", "violations", "formatters")
	files := typedSources(t, root, false, "cmd")
	t.Run("JSON output types", func(t *testing.T) {
		want := []string{
			"printBadJSON.Embedded.Promoted",
			"printBadJSON.Pointer",
			"printBadJSON.Containers[*][]",
			"printBadJSON.Wrapped",
			"printBadJSON.Named",
		}
		var got []string
		for _, violation := range jsonResultSliceViolations(files) {
			path, _, _ := strings.Cut(violation.message, " ")
			got = append(got, path)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("violating JSON paths = %v, want %v", got, want)
		}
	})
	t.Run("writer type", func(t *testing.T) {
		want := []string{"printBadText", "printValueText", "writeBadText", "printGraphDot", "writeQueryPageNumberText", "printCacheListText"}
		var got []string
		for _, violation := range textFormatterWriterViolations(files) {
			name, _, _ := strings.Cut(violation.message, " ")
			got = append(got, name)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("violating text formatters = %v, want %v", got, want)
		}
	})
	t.Run("formatter source renamed out of production", func(t *testing.T) {
		for i := range files {
			files[i].path = filepath.Join(filepath.Dir(files[i].path), strings.TrimSuffix(filepath.Base(files[i].path), ".go")+"_test.go")
		}
		for name, check := range map[string]func([]sourceFile) []sourceDiagnostic{
			"JSON": jsonResultSliceViolations,
			"text": textFormatterWriterViolations,
		} {
			if got := check(files); len(got) != 1 || !strings.Contains(got[0].message, "did not find any") {
				t.Errorf("%s formatter discovery = %v, want missing-target violation", name, got)
			}
		}
	})
}
