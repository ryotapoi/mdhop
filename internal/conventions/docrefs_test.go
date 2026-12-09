package conventions

import (
	"go/ast"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Agent instructions name files, functions, and tests that agents then open or
// run. A rename that leaves these references behind silently drops a gate.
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
	declared := declaredNames(t)
	goFileNames := map[string]bool{}
	for _, dir := range []string{"cmd", "internal"} {
		for _, file := range goFiles(t, dir, true) {
			goFileNames[filepath.Base(file.path)] = true
		}
	}

	for _, doc := range markdownFiles(t, root) {
		data, err := os.ReadFile(filepath.Join(root, doc))
		if err != nil {
			t.Fatal(err)
		}
		for lineNo, line := range strings.Split(string(data), "\n") {
			where := doc + ":" + strconv.Itoa(lineNo+1)
			for _, m := range markdownLink.FindAllStringSubmatch(codeSpan.ReplaceAllString(line, ""), -1) {
				target := m[1]
				if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
					continue
				}
				if _, err := os.Stat(filepath.Join(root, filepath.Dir(doc), target)); err != nil {
					t.Errorf("%s links to missing %s", where, target)
				}
			}
			if _, skip := skipGoNameChecks[doc]; skip {
				continue
			}
			for _, m := range codeSpan.FindAllStringSubmatch(line, -1) {
				span := m[1]
				for _, name := range goFileName.FindAllStringSubmatch(span, -1) {
					if !goFileNames[name[1]] {
						t.Errorf("%s names missing Go file %s", where, name[1])
					}
				}
				if goIdentifier.MatchString(span) && !declared[span] {
					t.Errorf("%s names missing identifier %s", where, span)
				}
				for _, ref := range testFunctionRef.FindAllString(span, -1) {
					if !declaredPrefix(declared, ref) {
						t.Errorf("%s names missing test %s", where, ref)
					}
				}
			}
		}
	}
}

func markdownFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	for _, entry := range agentInstructionFiles {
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
			t.Fatal(err)
		}
	}
	return files
}

func declaredNames(t *testing.T) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, dir := range []string{"cmd", "internal"} {
		for _, file := range goFiles(t, dir, true) {
			ast.Inspect(file.ast, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncDecl:
					names[n.Name.Name] = true
				case *ast.TypeSpec:
					names[n.Name.Name] = true
				case *ast.ValueSpec:
					for _, name := range n.Names {
						names[name.Name] = true
					}
				case *ast.Field:
					for _, name := range n.Names {
						names[name.Name] = true
					}
				}
				return true
			})
		}
	}
	return names
}

// declaredPrefix accepts -run patterns such as ^TestRunMove, which select
// every test whose name starts with the reference.
func declaredPrefix(declared map[string]bool, ref string) bool {
	for name := range declared {
		if strings.HasPrefix(name, ref) {
			return true
		}
	}
	return false
}
