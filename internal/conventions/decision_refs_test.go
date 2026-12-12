package conventions

import (
	"bytes"
	"go/ast"
	"go/token"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	markdownAST "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	decisionFile       = regexp.MustCompile(`^([0-9]{4})-[A-Za-z0-9_-]+\.md$`)
	decisionNumber     = regexp.MustCompile(`\bADR\s+([0-9]{4})\b`)
	decisionPath       = regexp.MustCompile(`\bdecisions/([0-9]{4}\b[A-Za-z0-9_.-]*)`)
	undefinedShorthand = regexp.MustCompile(`\b(?:Pattern\s+[AB]|D(?:10|4)|CHANGE[-]VERIFY)\b`)
)

func TestNoReferencesToSupersededDecisions(t *testing.T) {
	root := repoRoot(t)
	docs := requireMarkdownFiles(t, root, slices.Concat(agentInstructionFiles, []string{"README.md", "README.ja.md", "decisions"})...)
	current := readCurrentDecisions(t, root)
	for _, issue := range documentationDiagnostics(t, root, docs, repositorySources(t), current.referenceProblems) {
		t.Errorf("%s %s", issue.position, issue.message)
	}
}

func TestNoUndefinedShorthand(t *testing.T) {
	root := repoRoot(t)
	docs := requireMarkdownFiles(t, root, slices.Concat(agentInstructionFiles, []string{"README.md", "README.ja.md", "decisions"})...)
	for _, issue := range documentationDiagnostics(t, root, docs, repositorySources(t), shorthandProblems) {
		t.Errorf("%s %s", issue.position, issue.message)
	}
}

type currentDecisions struct {
	numbers map[string]bool
	paths   map[string]bool
}

func readCurrentDecisions(t *testing.T, root string) currentDecisions {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(root, "decisions"))
	if err != nil {
		t.Fatal(err)
	}
	current := currentDecisions{numbers: map[string]bool{}, paths: map[string]bool{}}
	for _, entry := range files {
		id := decisionFile.FindStringSubmatch(entry.Name())
		if entry.IsDir() || id == nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, "decisions", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		if len(lines) == 0 || lines[0] != "---" {
			continue
		}
		for _, line := range lines[1:] {
			if line == "---" {
				break
			}
			if line == "status: current" {
				current.numbers[id[1]] = true
				current.paths[entry.Name()] = true
				break
			}
		}
	}
	return current
}

func (current currentDecisions) referenceProblems(name, value string, report func(int, string)) {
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
		if !current.paths[target] {
			reportOnce(line, target, "decision path "+target+" has no current decision; cite the current test or requirement")
		}
	}
	for lineNo, line := range strings.Split(value, "\n") {
		for _, ref := range decisionNumber.FindAllStringSubmatch(line, -1) {
			if !current.numbers[ref[1]] {
				reportOnce(lineNo, ref[1], "decision "+ref[1]+" is retired or absent; cite the current test or requirement")
			}
		}
		for _, ref := range decisionPath.FindAllStringSubmatch(line, -1) {
			checkPath(lineNo, strings.TrimRight(ref[1], "."))
		}
	}
	markdownDecisionPaths(name, value, current.paths, checkPath)
}

var decisionMarkdownParser = goldmark.DefaultParser()

func markdownDecisionPaths(name, value string, current map[string]bool, report func(int, string)) {
	if !strings.Contains(value, "]") {
		return
	}

	source := []byte(value)
	context := parser.NewContext()
	document := decisionMarkdownParser.Parse(text.NewReader(source), parser.WithContext(context))
	type destination struct {
		raw  []byte
		path string
	}
	unlocated := make(map[*byte]destination)
	collect := func(raw []byte) {
		if len(raw) == 0 {
			return
		}
		link, err := url.Parse(string(util.URLEscape(raw, true)))
		if err != nil || link.IsAbs() || link.Host != "" || link.Path == "" {
			return
		}
		resolved := path.Join(path.Dir(name), link.Path)
		if strings.HasPrefix(link.Path, "/") {
			resolved = strings.TrimPrefix(link.Path, "/")
		}
		if ref := decisionPath.FindStringSubmatch(resolved); ref != nil && !current[ref[1]] {
			unlocated[&raw[0]] = destination{raw, ref[1]}
		}
	}
	for _, ref := range context.References() {
		collect(ref.Destination())
	}
	markdownAST.Walk(document, func(node markdownAST.Node, entering bool) (markdownAST.WalkStatus, error) {
		if entering {
			switch node := node.(type) {
			case *markdownAST.Link:
				collect(node.Destination)
			case *markdownAST.Image:
				collect(node.Destination)
			}
		}
		return markdownAST.WalkContinue, nil
	})
	if len(unlocated) == 0 {
		return
	}

	line := 0
	for offset := range source {
		start := &source[offset]
		if dest, ok := unlocated[start]; ok {
			report(line, dest.path)
			delete(unlocated, start)
		}
		if *start == '\n' {
			line++
		}
	}
	for _, dest := range unlocated {
		offset := max(0, bytes.Index(source, dest.raw))
		report(bytes.Count(source[:offset], []byte{'\n'}), dest.path)
	}
}

func shorthandProblems(_ string, value string, report func(int, string)) {
	for lineNo, line := range strings.Split(value, "\n") {
		for _, shorthand := range undefinedShorthand.FindAllString(line, -1) {
			report(lineNo, "undefined shorthand "+strconv.Quote(shorthand)+"; name the behavior or rule")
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
