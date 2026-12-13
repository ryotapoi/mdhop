package conventions

import (
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"
)

type metaCommand struct {
	name     string
	receiver string
	forbids  func(types.Object) bool
}

func TestMetaCommandsStayApart(t *testing.T) {
	root := repoRoot(t)
	for _, issue := range metaCommandViolations(root, repositorySources(t)) {
		t.Errorf("%s: %s", issue.position, issue.message)
	}
}

type metaDefinition struct {
	file sourceFile
	node ast.Node
}

func metaCommandViolations(root string, files []sourceFile) []sourceDiagnostic {
	commands := []metaCommand{
		{"MetaCheck", "", schemaCheckDependency},
		{"MetaCheck", "ConfiguredVault", schemaCheckDependency},
		{"MetaValidate", "", referenceCheckDependency},
		{"MetaValidate", "ConfiguredVault", referenceCheckDependency},
		{"Diagnose", "", schemaCheckDependency},
	}
	definitions := map[string][]metaDefinition{}
	entries := map[string][]metaDefinition{}
	for _, file := range files {
		if !strings.HasSuffix(file.pkg.Path(), "/internal/core") || strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		for _, decl := range file.ast.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Body == nil {
					continue
				}
				fn := file.info.Defs[decl.Name].(*types.Func)
				def := metaDefinition{file, decl}
				definitions[fn.FullName()] = append(definitions[fn.FullName()], def)
				key := methodReceiverName(fn) + "." + fn.Name()
				entries[key] = append(entries[key], def)
			case *ast.GenDecl:
				if decl.Tok != token.VAR {
					continue
				}
				for _, spec := range decl.Specs {
					value := spec.(*ast.ValueSpec)
					for _, name := range value.Names {
						obj := file.info.Defs[name]
						if obj != nil {
							key := metaObjectKey(obj)
							definitions[key] = append(definitions[key], metaDefinition{file, value})
						}
					}
				}
			}
		}
	}

	var issues []sourceDiagnostic
	visited := map[string]map[ast.Node]bool{}
	for _, command := range commands {
		key := command.receiver + "." + command.name
		if len(entries[key]) == 0 {
			issues = append(issues, sourceDiagnostic{
				position: token.Position{Filename: filepath.Join(root, "internal/core")},
				message:  "meta command boundary is missing " + strings.TrimPrefix(key, "."),
			})
			continue
		}
		seen := visited[command.name]
		if seen == nil {
			seen = map[ast.Node]bool{}
			visited[command.name] = seen
		}
		var visit func(metaDefinition)
		visit = func(def metaDefinition) {
			if seen[def.node] {
				return
			}
			seen[def.node] = true
			ast.Inspect(def.node, func(node ast.Node) bool {
				id, ok := node.(*ast.Ident)
				if !ok {
					return true
				}
				obj := def.file.info.Uses[id]
				if obj == nil {
					return true
				}
				dependency := obj
				if alias, ok := obj.(*types.TypeName); ok && alias.IsAlias() {
					if named, ok := types.Unalias(alias.Type()).(*types.Named); ok {
						dependency = named.Obj()
					}
				}
				if command.forbids(dependency) {
					issues = append(issues, sourceDiagnostic{
						position: def.file.fset.Position(id.Pos()),
						message:  command.name + " must not depend on " + dependency.Name(),
					})
					return true
				}
				if !sharedMetaConfigReader(obj) {
					for _, next := range definitions[metaObjectKey(obj)] {
						visit(next)
					}
				}
				return true
			})
		}
		for _, entry := range entries[key] {
			visit(entry)
		}
	}
	return issues
}

func metaObjectKey(obj types.Object) string {
	if fn, ok := obj.(*types.Func); ok {
		return fn.Origin().FullName()
	}
	if obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope() {
		return obj.Pkg().Path() + "." + obj.Name()
	}
	return ""
}

func sharedMetaConfigReader(obj types.Object) bool {
	if obj.Pkg() == nil || !strings.HasSuffix(obj.Pkg().Path(), "/internal/core") {
		return false
	}
	return packageObject(obj, obj.Pkg().Path(), "LoadConfig") ||
		obj.Name() == "loadConfig" && methodReceiverName(obj) == "ConfiguredVault"
}

func schemaCheckDependency(obj types.Object) bool {
	if obj.Pkg() == nil || !strings.HasSuffix(obj.Pkg().Path(), "/internal/core") {
		return false
	}
	if obj.Name() == "MetaValidate" && methodReceiverName(obj) == "ConfiguredVault" {
		return true
	}
	if field, ok := obj.(*types.Var); ok && field.IsField() && (field.Name() == "Types" || field.Name() == "Profiles") {
		if config := obj.Pkg().Scope().Lookup("MetaConfig"); config != nil {
			member, _, _ := types.LookupFieldOrMethod(config.Type(), false, obj.Pkg(), field.Name())
			return field == member
		}
	}
	if obj.Parent() != obj.Pkg().Scope() {
		return false
	}
	switch obj.Name() {
	case "MetaValidate", "MetaValidateOptions", "MetaValidateResult", "MetaViolation", "MetaViolationReason",
		"MetaTypeInfo", "MetaTypeName", "MetaRequireProfile":
		return true
	default:
		return false
	}
}

func referenceCheckDependency(obj types.Object) bool {
	if obj.Pkg() == nil {
		return false
	}
	if strings.HasSuffix(obj.Pkg().Path(), "/internal/resolution") {
		return true
	}
	if !strings.HasSuffix(obj.Pkg().Path(), "/internal/core") {
		return false
	}
	receiver := methodReceiverName(obj)
	if receiver == "resolveMaps" || receiver == "ConfiguredVault" && obj.Name() == "MetaCheck" {
		return true
	}
	if obj.Parent() != obj.Pkg().Scope() {
		return false
	}
	switch obj.Name() {
	case "MetaCheck", "MetaCheckOptions", "MetaCheckResult", "MetaIssue", "MetaValueKind", "resolveMaps":
		return true
	default:
		return false
	}
}

func TestMetaCommandViolationsForFixture(t *testing.T) {
	root := violationFixtureRoot(t, "meta-commands")
	files := typedSources(t, root, false, "internal")
	expectSourceDiagnostics(t, root, map[lintLocation]string{
		{"internal/core/meta.go", 18, ""}: "MetaCheck must not depend on MetaViolation",
		{"internal/core/meta.go", 24, ""}: "MetaValidate must not depend on resolveMaps",
		{"internal/core/meta.go", 29, ""}: "MetaValidate must not depend on Resolve",
		{"internal/core/meta.go", 31, ""}: "Diagnose must not depend on MetaValidate",
	}, metaCommandViolations(root, files))
	issues := metaCommandViolations(root, nil)
	if len(issues) != 5 {
		t.Errorf("expected 5 missing meta command entry points, got %v", issues)
	}
}
