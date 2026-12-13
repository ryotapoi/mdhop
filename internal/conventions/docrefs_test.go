package conventions

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	markdownAST "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

var agentInstructionFiles = []string{"AGENTS.md", "docs", ".agents/skills"}

const requirementsDoc = "docs/requirements.md"

var skipGoNameChecks = map[string]string{
	"docs/licensing.md": "names files inside third-party modules",
}

var (
	codeSpan        = regexp.MustCompile("`([^`\n]+)`")
	markdownLink    = regexp.MustCompile(`\]\(([^)#\s]+)(?:#[^)]*)?\)`)
	goFileName      = regexp.MustCompile(`(?:^|[\s(/])([A-Za-z0-9_]+\.go)\b`)
	goIdentifier    = regexp.MustCompile(`^[a-z][a-z0-9]*[A-Z][A-Za-z0-9]*$`)
	testFunctionRef = regexp.MustCompile(`\b(?:Test|Fuzz|Benchmark)[A-Z][A-Za-z0-9_]*`)
)

type markdownCodeSpan struct {
	value string
	line  int
}

func markdownCodeSpans(source []byte) []markdownCodeSpan {
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	source = bytes.ReplaceAll(source, []byte("\r"), []byte("\n"))
	var spans []markdownCodeSpan
	document := goldmark.DefaultParser().Parse(text.NewReader(source))
	markdownAST.Walk(document, func(node markdownAST.Node, entering bool) (markdownAST.WalkStatus, error) {
		span, ok := node.(*markdownAST.CodeSpan)
		if !ok || !entering {
			return markdownAST.WalkContinue, nil
		}
		var value strings.Builder
		start := -1
		for child := span.FirstChild(); child != nil; child = child.NextSibling() {
			part := child.(*markdownAST.Text)
			raw := part.Value(source)
			if start < 0 && len(bytes.TrimSpace(raw)) != 0 {
				start = part.Segment.Start
			}
			value.Write(raw)
		}
		if start >= 0 {
			spans = append(spans, markdownCodeSpan{
				value: strings.ReplaceAll(value.String(), "\n", " "),
				line:  bytes.Count(source[:start], []byte("\n")) + 1,
			})
		}
		return markdownAST.WalkSkipChildren, nil
	})
	return spans
}

func TestMarkdownCodeSpansNormalizeLineEndings(t *testing.T) {
	want := markdownCodeSpan{value: "TestContractLinked", line: 2}
	for _, ending := range []string{"\n", "\r\n", "\r"} {
		source := strings.Join([]string{"A reference `", want.value, "`."}, ending)
		if got := markdownCodeSpans([]byte(source)); len(got) != 1 || got[0] != want {
			t.Errorf("code spans with line ending %q = %+v, want %+v", ending, got, want)
		}
	}
}

func TestAgentInstructionsReferenceExistingCode(t *testing.T) {
	root := repoRoot(t)
	docs := requireMarkdownFiles(t, root, agentInstructionFiles...)
	for _, violation := range agentInstructionViolations(t, root, docs, repositorySources(t)) {
		t.Errorf("%s:%d %s", violation.position.Filename, violation.position.Line, violation.message)
	}
}

func TestAgentInstructionViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "docrefs")
	want := map[lintLocation]string{
		{"AGENTS.md", 5, ""}:  "links to missing deleted.go",
		{"AGENTS.md", 6, ""}:  "names missing Go file deleted.go",
		{"AGENTS.md", 7, ""}:  "names missing identifier missingName",
		{"AGENTS.md", 8, ""}:  "names missing test TestAbsent",
		{"AGENTS.md", 9, ""}:  "names missing test TestPresent",
		{"AGENTS.md", 10, ""}: "names missing test TestValue",
		{"AGENTS.md", 11, ""}: "names missing test TestMethod",
		{"AGENTS.md", 12, ""}: "names missing test TestWrongSignature",
		{"AGENTS.md", 13, ""}: "names missing test TestProduction",
	}
	files := typedSources(t, fixture, true, ".")
	expectSourceDiagnostics(t, fixture, want, agentInstructionViolations(t, fixture, []string{"AGENTS.md"}, files))
}

func TestContractTestsNamedInRequirements(t *testing.T) {
	root := repoRoot(t)
	for _, issue := range unnamedContractTests(t, root, repositorySources(t)) {
		t.Errorf("%s: %s", issue.position, issue.message)
	}
}

func TestRequirementReferencesForFixture(t *testing.T) {
	root := violationFixtureRoot(t, "docrefs")
	files := typedSources(t, root, true, ".")
	expectSourceDiagnostics(t, root, map[lintLocation]string{
		{"docs/requirements.md", 5, ""}:  "names missing test TestBoundaryMissingSuffix",
		{"docs/requirements.md", 12, ""}: "names missing test TestRemovedFromMultilineSpan",
	}, agentInstructionViolations(t, root, []string{requirementsDoc}, files))
	expectSourceDiagnostics(t, root, map[lintLocation]string{
		{"known_test.go", 13, ""}: "TestBoundaryMissingSuffixVariant must be named in docs/requirements.md",
		{"known_test.go", 15, ""}: "TestContractUnlinked must be named in docs/requirements.md",
	}, unnamedContractTests(t, root, files))
}

func unnamedContractTests(t *testing.T, root string, files []sourceFile) []sourceDiagnostic {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join(root, requirementsDoc))
	if err != nil {
		t.Fatal(err)
	}
	referenced := map[string]bool{}
	for _, span := range markdownCodeSpans(doc) {
		referenced[span.value] = true
	}
	var violations []sourceDiagnostic
	for name, position := range declaredTests(files) {
		if (strings.HasPrefix(name, "TestContract") || strings.HasPrefix(name, "TestBoundary")) && !referenced[name] {
			violations = append(violations, sourceDiagnostic{position: position, message: name + " must be named in " + requirementsDoc})
		}
	}
	return violations
}

func agentInstructionViolations(t *testing.T, root string, docs []string, files []sourceFile) []sourceDiagnostic {
	t.Helper()
	declared := declaredNames(files)
	tests := declaredTests(files)
	goFileNames := map[string]bool{}
	for _, file := range files {
		goFileNames[filepath.Base(file.path)] = true
	}

	var violations []sourceDiagnostic
	for _, doc := range docs {
		path := filepath.Join(root, doc)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		report := func(line int, message string) {
			position := token.Position{Filename: path, Line: line}
			violations = append(violations, sourceDiagnostic{position: position, message: message})
		}
		for lineNo, line := range strings.Split(string(data), "\n") {
			for _, m := range markdownLink.FindAllStringSubmatch(codeSpan.ReplaceAllString(line, ""), -1) {
				target := m[1]
				if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
					continue
				}
				if _, err := os.Stat(filepath.Join(root, filepath.Dir(doc), target)); err != nil {
					report(lineNo+1, "links to missing "+target)
				}
			}
		}
		if _, skip := skipGoNameChecks[doc]; skip {
			continue
		}
		for _, span := range markdownCodeSpans(data) {
			for _, name := range goFileName.FindAllStringSubmatch(span.value, -1) {
				if !goFileNames[name[1]] {
					report(span.line, "names missing Go file "+name[1])
				}
			}
			if goIdentifier.MatchString(span.value) && !declared[span.value] {
				report(span.line, "names missing identifier "+span.value)
			}
			for _, ref := range testFunctionRef.FindAllString(span.value, -1) {
				if _, found := tests[ref]; !found {
					report(span.line, "names missing test "+ref)
				}
			}
		}
	}
	return violations
}

func requireMarkdownFiles(t *testing.T, root string, entries ...string) []string {
	t.Helper()
	files, err := markdownFiles(root, entries...)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func markdownFiles(root string, entries ...string) ([]string, error) {
	var files []string
	for _, entry := range entries {
		before := len(files)
		err := filepath.WalkDir(filepath.Join(root, entry), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".md") {
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(files) == before {
			return nil, fmt.Errorf("no Markdown files under %s", entry)
		}
	}
	return files, nil
}

func declaredNames(files []sourceFile) map[string]bool {
	names := map[string]bool{}
	for _, file := range files {
		add := func(ident *ast.Ident) {
			if object := file.info.Defs[ident]; object != nil {
				names[object.Name()] = true
			}
		}
		ast.Inspect(file.ast, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				add(n.Name)
			case *ast.TypeSpec:
				add(n.Name)
			case *ast.ValueSpec:
				for _, name := range n.Names {
					add(name)
				}
			case *ast.Field:
				for _, name := range n.Names {
					add(name)
				}
			}
			return true
		})
	}
	return names
}

func declaredTests(files []sourceFile) map[string]token.Position {
	tests := map[string]token.Position{}
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		for _, decl := range file.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil || testFunctionRef.FindString(fn.Name.Name) != fn.Name.Name {
				continue
			}
			signature := file.info.Defs[fn.Name].(*types.Func).Signature()
			if signature.Params().Len() != 1 || signature.Results().Len() != 0 || signature.TypeParams().Len() != 0 || signature.Variadic() {
				continue
			}
			pointer, ok := types.Unalias(signature.Params().At(0).Type()).(*types.Pointer)
			if !ok {
				continue
			}
			param, ok := types.Unalias(pointer.Elem()).(*types.Named)
			kind := map[byte]string{'T': "T", 'F': "F", 'B': "B"}[fn.Name.Name[0]]
			if ok && packageObject(param.Obj(), "testing", kind) {
				tests[fn.Name.Name] = file.fset.Position(fn.Pos())
			}
		}
	}
	return tests
}
