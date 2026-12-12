package conventions

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/ryotapoi/mdhop"

type sourceFile struct {
	path string
	fset *token.FileSet
	ast  *ast.File
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func goFiles(t *testing.T, dir string, includeTests bool) []sourceFile {
	t.Helper()
	return goFilesAt(t, repoRoot(t), dir, includeTests)
}

func goFilesAt(t *testing.T, root, dir string, includeTests bool) []sourceFile {
	t.Helper()
	var files []sourceFile
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		if !includeTests && strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, sourceFile{path: filepath.ToSlash(rel), fset: fset, ast: file})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no Go files under %s", dir)
	}
	return files
}

func productionFiles(t *testing.T, dirs ...string) []sourceFile {
	t.Helper()
	var files []sourceFile
	for _, dir := range dirs {
		files = append(files, goFiles(t, dir, false)...)
	}
	return files
}

func (f sourceFile) position(node ast.Node) string {
	p := f.fset.Position(node.Pos())
	return f.path + ":" + strconv.Itoa(p.Line)
}

func (f sourceFile) imports() map[string]*ast.ImportSpec {
	imports := map[string]*ast.ImportSpec{}
	for _, spec := range f.ast.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err == nil {
			imports[path] = spec
		}
	}
	return imports
}

// localName returns the identifier that refers to importPath in this file.
func (f sourceFile) localName(importPath string) (string, bool) {
	spec, ok := f.imports()[importPath]
	if !ok {
		return "", false
	}
	if spec.Name != nil {
		return spec.Name.Name, true
	}
	return importPath[strings.LastIndex(importPath, "/")+1:], true
}

// selectors calls visit for each pkg.Name selector that refers to importPath.
func (f sourceFile) selectors(importPath string, visit func(name string, node ast.Node)) {
	local, ok := f.localName(importPath)
	if !ok {
		return
	}
	ast.Inspect(f.ast, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == local {
			visit(sel.Sel.Name, sel)
		}
		return true
	})
}
