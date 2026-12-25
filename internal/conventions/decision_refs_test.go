package conventions

import (
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const retiredDecisionDir = "decisions"

var (
	decisionNumber = regexp.MustCompile(`\bADR\s+([0-9]{4})\b`)
	decisionPath   = regexp.MustCompile(`\b` + retiredDecisionDir + `/[A-Za-z0-9_/.-]*`)
)

func TestNoReferencesToDecisions(t *testing.T) {
	root := repoRoot(t)
	docs := requireMarkdownFiles(t, root, slices.Concat(agentInstructionFiles, []string{"README.md", "README.ja.md"})...)
	for _, issue := range documentationDiagnostics(t, root, docs, repositorySources(t), decisionReferenceProblems) {
		t.Errorf("%s %s", issue.position, issue.message)
	}
}

func decisionReferenceProblems(name, value string, report func(int, string)) {
	type referenceAtLine struct {
		line   int
		target string
	}
	found := make(map[referenceAtLine]bool)
	reportOnce := func(line int, target, message string) {
		location := referenceAtLine{line, target}
		if !found[location] {
			report(line, message)
			found[location] = true
		}
	}
	checkPath := func(line int, target string) {
		reportOnce(line, target, "decision path "+target+" was removed; cite the current test or requirement")
	}
	for lineNo, line := range strings.Split(value, "\n") {
		for _, ref := range decisionNumber.FindAllStringSubmatch(line, -1) {
			reportOnce(lineNo, ref[1], "decision "+ref[1]+" was removed; cite the current test or requirement")
		}
		for _, ref := range decisionPath.FindAllString(line, -1) {
			checkPath(lineNo, strings.TrimRight(ref, "."))
		}
	}
}

func documentationDiagnostics(t *testing.T, root string, docs []string, files []sourceFile, check func(string, string, func(int, string))) []sourceDiagnostic {
	t.Helper()
	var issues []sourceDiagnostic
	checkText := func(name string, position token.Position, value string) {
		check(name, value, func(offset int, problem string) {
			at := position
			at.Line += offset
			issues = append(issues, sourceDiagnostic{position: at, message: problem})
		})
	}
	for _, doc := range docs {
		filename := filepath.Join(root, doc)
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		checkText(doc, token.Position{Filename: filename, Line: 1}, string(data))
	}
	for _, file := range files {
		for _, group := range file.ast.Comments {
			for _, comment := range group.List {
				checkText(file.path, file.fset.Position(comment.Pos()), comment.Text)
			}
		}
		ast.Inspect(file.ast, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if ok && literal.Kind == token.STRING {
				value, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatalf("%s: %v", file.position(literal), err)
				}
				if !strings.HasPrefix(literal.Value, "`") {
					value = strings.ReplaceAll(value, "\n", " ")
				}
				checkText(file.path, file.fset.Position(literal.Pos()), value)
			}
			return true
		})
	}
	return issues
}
