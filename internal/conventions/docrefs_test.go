package conventions

import (
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var agentInstructionFiles = []string{"AGENTS.md", "docs", ".agents/skills"}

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
		{"AGENTS.md", 5, ""}: "links to missing deleted.go",
		{"AGENTS.md", 6, ""}: "names missing Go file deleted.go",
		{"AGENTS.md", 7, ""}: "names missing identifier missingName",
		{"AGENTS.md", 8, ""}: "names missing test TestAbsent",
	}
	files := typedSources(t, fixture, true, ".")
	expectSourceDiagnostics(t, fixture, want, agentInstructionViolations(t, fixture, []string{"AGENTS.md"}, files))
}

func agentInstructionViolations(t *testing.T, root string, docs []string, files []sourceFile) []sourceDiagnostic {
	t.Helper()
	declared := declaredNames(files)
	goFileNames := map[string]bool{}
	for _, file := range files {
		goFileNames[filepath.Base(file.path)] = true
	}

	var violations []sourceDiagnostic
	for _, doc := range docs {
		data, err := os.ReadFile(filepath.Join(root, doc))
		if err != nil {
			t.Fatal(err)
		}
		for lineNo, line := range strings.Split(string(data), "\n") {
			position := token.Position{Filename: filepath.Join(root, doc), Line: lineNo + 1}
			report := func(message string) {
				violations = append(violations, sourceDiagnostic{position: position, message: message})
			}
			for _, m := range markdownLink.FindAllStringSubmatch(codeSpan.ReplaceAllString(line, ""), -1) {
				target := m[1]
				if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
					continue
				}
				if _, err := os.Stat(filepath.Join(root, filepath.Dir(doc), target)); err != nil {
					report("links to missing " + target)
				}
			}
			if _, skip := skipGoNameChecks[doc]; skip {
				continue
			}
			for _, m := range codeSpan.FindAllStringSubmatch(line, -1) {
				span := m[1]
				for _, name := range goFileName.FindAllStringSubmatch(span, -1) {
					if !goFileNames[name[1]] {
						report("names missing Go file " + name[1])
					}
				}
				if goIdentifier.MatchString(span) && !declared[span] {
					report("names missing identifier " + span)
				}
				for _, ref := range testFunctionRef.FindAllString(span, -1) {
					if !declaredPrefix(declared, ref) {
						report("names missing test " + ref)
					}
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

func declaredPrefix(declared map[string]bool, ref string) bool {
	for name := range declared {
		if strings.HasPrefix(name, ref) {
			return true
		}
	}
	return false
}
