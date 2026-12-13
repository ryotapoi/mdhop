package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"
)

func jsonEncoderPayloads(t *testing.T) map[string][]types.Type {
	t.Helper()
	goList := exec.Command("go", "list", "-buildvcs=false", "-deps", "-export", "-json", ".")
	var stderr bytes.Buffer
	goList.Stderr = &stderr
	output, err := goList.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}

	type listedPackage struct {
		ImportPath string
		Dir        string
		GoFiles    []string
		Export     string
		DepOnly    bool
	}
	var cli listedPackage
	exports := make(map[string]string)
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var pkg listedPackage
		err := decoder.Decode(&pkg)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if pkg.DepOnly {
			exports[pkg.ImportPath] = pkg.Export
		} else {
			cli = pkg
		}
	}

	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range cli.GoFiles {
		file, err := parser.ParseFile(fset, filepath.Join(cli.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		t.Fatal("go list returned no CLI source files")
	}
	config := types.Config{
		Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			file := exports[path]
			if file == "" {
				return nil, fmt.Errorf("no export data for %s", path)
			}
			return os.Open(file)
		}),
	}
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue), Uses: make(map[*ast.Ident]types.Object)}
	pkg, err := config.Check(cli.ImportPath, fset, files, info)
	if err != nil {
		t.Fatal(err)
	}

	encoder := pkg.Scope().Lookup("encodeJSON")
	if encoder == nil {
		t.Fatal("CLI package has no JSON encoder")
	}
	payloads := make(map[string][]types.Type)
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				if callee, ok := call.Fun.(*ast.Ident); ok && info.Uses[callee] == encoder {
					payloads[fn.Name.Name] = append(payloads[fn.Name.Name], info.TypeOf(call.Args[1]))
				}
				return true
			})
		}
	}
	return payloads
}

type jsonField struct {
	typ                  types.Type
	depth                int
	tagged, omit, quoted bool
}

func visibleJSONFields(root *types.Struct) map[string]jsonField {
	candidates := make(map[string][]jsonField)
	var visit func(*types.Struct, []*types.Struct)
	visit = func(shape *types.Struct, ancestors []*types.Struct) {
		if slices.Contains(ancestors, shape) {
			return
		}
		ancestors = append(ancestors, shape)
		for i := 0; i < shape.NumFields(); i++ {
			field := shape.Field(i)
			underlying := field.Type().Underlying()
			if pointer, ok := underlying.(*types.Pointer); ok {
				underlying = pointer.Elem().Underlying()
			}
			embedded, embedsStruct := underlying.(*types.Struct)
			if !field.Exported() && !(field.Embedded() && embedsStruct) {
				continue
			}
			tag := reflect.StructTag(shape.Tag(i)).Get("json")
			if tag == "-" {
				continue
			}
			name, options, _ := strings.Cut(tag, ",")
			validName := name != "" && strings.IndexFunc(name, func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", r)
			}) < 0
			if !validName && field.Embedded() && embedsStruct {
				visit(embedded, ancestors)
				continue
			}
			if !validName {
				name = field.Name()
			}
			opts := strings.Split(options, ",")
			candidates[name] = append(candidates[name], jsonField{
				typ: field.Type(), depth: len(ancestors), tagged: validName,
				omit:   slices.Contains(opts, "omitempty") || slices.Contains(opts, "omitzero"),
				quoted: slices.Contains(opts, "string"),
			})
		}
	}
	visit(root, nil)

	fields := make(map[string]jsonField)
	for name, group := range candidates {
		slices.SortFunc(group, func(a, b jsonField) int {
			if a.depth != b.depth {
				return a.depth - b.depth
			}
			if a.tagged == b.tagged {
				return 0
			}
			if a.tagged {
				return -1
			}
			return 1
		})
		best := group[0]
		if len(group) == 1 || best.depth != group[1].depth || best.tagged != group[1].tagged {
			fields[name] = best
		}
	}
	return fields
}

func collectJSONType(t *testing.T, lines map[string]bool, path string, typ types.Type, omit, quoted bool, ancestors ...types.Type) {
	t.Helper()
	if slices.Contains(ancestors, typ) {
		t.Fatalf("%s: recursive JSON type %s", path, typ)
	}
	ancestors = append(ancestors, typ)
	if named, ok := types.Unalias(typ).(*types.Named); ok && named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "github.com/ryotapoi/mdhop/cmd/mdhop" && named.TypeArgs().Len() == 1 {
		value := named.TypeArgs().At(0)
		switch named.Obj().Name() {
		case "optional", "selection":
			if !omit {
				lines[path+" null"] = true
			}
			collectJSONType(t, lines, path, value, omit, quoted, ancestors...)
			return
		case "jsonList":
			typ = types.NewSlice(value)
		}
	}
	switch shape := typ.Underlying().(type) {
	case *types.Pointer:
		if !omit {
			lines[path+" null"] = true
		}
		collectJSONType(t, lines, path, shape.Elem(), omit, quoted, ancestors...)
	case *types.Interface:
		t.Fatalf("%s: declare concrete JSON types at the encoder call", path)
	case *types.Struct:
		lines[path+" object"] = true
		for name, field := range visibleJSONFields(shape) {
			collectJSONType(t, lines, jsonFieldPath(path, name), field.typ, field.omit, field.quoted, ancestors...)
		}
	case *types.Map:
		if !slices.ContainsFunc(ancestors, func(ancestor types.Type) bool {
			_, ok := ancestor.Underlying().(*types.Struct)
			return ok
		}) {
			t.Fatalf("%s: declare fixed JSON keys as struct fields", path)
		}
		lines[path+" object"] = true
		collectJSONType(t, lines, path+"[*]", shape.Elem(), false, false, ancestors...)
	case *types.Array, *types.Slice:
		elem := shape.(interface{ Elem() types.Type }).Elem()
		if _, slice := shape.(*types.Slice); slice {
			if basic, ok := elem.Underlying().(*types.Basic); ok && basic.Kind() == types.Uint8 {
				lines[path+" string"] = true
				return
			}
		}
		lines[path+" array"] = true
		collectJSONType(t, lines, path+"[]", elem, false, false, ancestors...)
	case *types.Basic:
		var kind string
		switch {
		case shape.Kind() == types.UntypedNil:
			kind = "null"
		case shape.Info()&types.IsString != 0:
			kind = "string"
		case shape.Info()&types.IsBoolean != 0:
			kind = "boolean"
		case shape.Info()&(types.IsInteger|types.IsFloat) != 0:
			kind = "number"
		default:
			t.Fatalf("%s: unsupported JSON type %s", path, typ)
		}
		if quoted {
			kind = "string"
		}
		lines[path+" "+kind] = true
	default:
		t.Fatalf("%s: unsupported JSON type %s", path, typ)
	}
}
