package conventions

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type sourceFile struct {
	path   string
	fset   *token.FileSet
	ast    *ast.File
	pkg    *types.Package
	info   *types.Info
	active bool
}

type sourceDiagnostic struct {
	position token.Position
	message  string
	linter   string
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func sourcePaths(root string, includeTests bool, dirs []string) ([]string, error) {
	var paths []string
	for _, dir := range dirs {
		before := len(paths)
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(path, ".go") && (includeTests || !strings.HasSuffix(path, "_test.go")) {
				paths = append(paths, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(paths) == before {
			return nil, fmt.Errorf("no Go files under %s", dir)
		}
	}
	return paths, nil
}

func syntaxFiles(t *testing.T, root string, dirs ...string) []sourceFile {
	t.Helper()
	var files []sourceFile
	fset := token.NewFileSet()
	paths, err := sourcePaths(root, true, dirs)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		node, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, sourceFile{path: relativeSourcePath(t, root, path), fset: fset, ast: node})
	}
	return files
}

func relativeSourcePath(t *testing.T, root, path string) string {
	t.Helper()
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

var loadRepositorySources = sync.OnceValues(func() ([]sourceFile, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return nil, err
	}
	return readTypedSources(root, true, []string{"cmd", "internal"})
})

func repositorySources(t *testing.T) []sourceFile {
	t.Helper()
	files, err := loadRepositorySources()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func typedSources(t *testing.T, root string, includeTests bool, dirs ...string) []sourceFile {
	t.Helper()
	files, err := readTypedSources(root, includeTests, dirs)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (f sourceFile) position(node ast.Node) string {
	p := f.fset.Position(node.Pos())
	return f.path + ":" + strconv.Itoa(p.Line)
}

func (f sourceFile) object(expr ast.Expr) types.Object {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return f.info.Uses[expr]
	case *ast.SelectorExpr:
		return f.info.Uses[expr.Sel]
	default:
		return nil
	}
}

func packageObject(object types.Object, path, name string) bool {
	return object != nil && object.Pkg() != nil && object.Pkg().Path() == path &&
		object.Parent() == object.Pkg().Scope() && object.Name() == name
}

func methodReceiverName(object types.Object) string {
	function, ok := object.(*types.Func)
	if !ok || function.Signature().Recv() == nil {
		return ""
	}
	receiver := types.Unalias(function.Signature().Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	if named, ok := receiver.(*types.Named); ok {
		return named.Obj().Name()
	}
	return ""
}
