package conventions

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

const commentBudgetPath = "internal/conventions/testdata/comment-budget.golden"
const commentBudgetBaseEnv = "MDHOP_COMMENT_BUDGET_BASE"

func TestCommentBudget(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, commentBudgetPath))
	if err != nil {
		t.Fatal(err)
	}
	budget, err := parseCommentBudget(data)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := worktreeCommentCounts(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range commentBudgetMismatches(actual, budget) {
		t.Error(issue)
	}
	base, err := baselineCommentBudget(root, os.Getenv(commentBudgetBaseEnv), budget)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range commentBudgetIncreases(base, budget) {
		t.Error(issue)
	}
}

func parseCommentBudget(data []byte) (map[string]int, error) {
	budget := make(map[string]int)
	if len(data) == 0 {
		return budget, nil
	}
	var previous string
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		name, value, _ := strings.Cut(line, "\t")
		count, err := strconv.Atoi(value)
		if err != nil || count <= 0 || strconv.Itoa(count) != value ||
			!budgetedGoPath(name) || name != path.Clean(name) || !filepath.IsLocal(name) {
			return nil, fmt.Errorf("%s: expected a repository-relative Go path, a tab and a positive count, got %q", commentBudgetPath, line)
		}
		if name <= previous {
			return nil, fmt.Errorf("%s: paths must be unique and sorted, got %q after %q", commentBudgetPath, name, previous)
		}
		budget[name] = count
		previous = name
	}
	return budget, nil
}

func budgetedGoPath(name string) bool {
	return strings.HasSuffix(name, ".go") && !slices.Contains(strings.Split(name, "/"), "testdata")
}

func worktreeCommentCounts(root string) (map[string]int, error) {
	paths, err := commentBudgetGit(root, "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", "*.go")
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for name := range strings.SplitSeq(string(paths), "\x00") {
		if !budgetedGoPath(name) {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if count := countCommentLines(name, src); count > 0 {
			counts[name] = count
		}
	}
	return counts, nil
}

var nolintCommentDirective = regexp.MustCompile(`^//nolint(:[a-zA-Z0-9_-]+(,[a-zA-Z0-9_-]+)*)?[ \t]*(//.*)?$`)

const generateDirective = "//go:generate"

func isGenerateCommand(source []byte) bool {
	line, err := bufio.NewReader(bytes.NewReader(source)).ReadSlice('\n')
	if err != nil {
		return false
	}
	args := strings.TrimSuffix(string(line[len(generateDirective)+1:len(line)-1]), "\r")
	words, shorthand := 0, false
	for args = strings.TrimLeft(args, " \t"); args != ""; args = strings.TrimLeft(args, " \t") {
		var word string
		if args[0] == '"' {
			quoted, err := strconv.QuotedPrefix(args)
			if err != nil {
				return false
			}
			word, _ = strconv.Unquote(quoted)
			args = args[len(quoted):]
			if args != "" && args[0] != ' ' && args[0] != '\t' {
				return false
			}
		} else if end := strings.IndexAny(args, " \t"); end >= 0 {
			word, args = args[:end], args[end:]
		} else {
			word, args = args, ""
		}
		if words == 0 {
			shorthand = word == "-command"
		}
		words++
	}
	return words > 0 && (!shorthand || words > 1)
}

const debugDirective = "//go:debug"

func isGoDebugSetting(args string) bool {
	key, value, ok := strings.Cut(strings.TrimSpace(args), "=")
	return ok && key != "" && !strings.ContainsAny(key, " \t,") && !strings.ContainsAny(value, " \t,")
}

const fixDirective = "//go:fix "

func hasFixInlineAction(text string) bool {
	args, ok := strings.CutPrefix(text, fixDirective)
	action, _, _ := strings.Cut(args, "//")
	return ok && strings.TrimSpace(action) == "inline"
}

func fixInlineCommentOffsets(name string, src []byte) map[int]bool {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	offsets := make(map[int]bool)
	if file == nil {
		return offsets
	}
	mark := func(group *ast.CommentGroup) {
		if group != nil {
			for _, comment := range group.List {
				if hasFixInlineAction(comment.Text) {
					offsets[fset.PositionFor(comment.Slash, false).Offset] = true
				}
			}
		}
	}
	for node := range ast.Preorder(file) {
		switch decl := node.(type) {
		case *ast.FuncDecl:
			mark(decl.Doc)
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if spec.Assign.IsValid() {
						mark(decl.Doc)
						mark(spec.Doc)
					}
				case *ast.ValueSpec:
					if decl.Tok == token.CONST {
						mark(decl.Doc)
						mark(spec.Doc)
					}
				}
			}
		}
	}
	return offsets
}

var cgoDirectiveField = regexp.MustCompile(`^(?:"(?:[^"\\]|\\.)*"|[^ \t\r"]+)`)

func isCgoLibrarySpelling(name string) bool {
	if strings.Contains(name, "..") {
		return false
	}
	for i, character := range name {
		switch {
		case character >= utf8.RuneSelf, 'a' <= character && character <= 'z',
			'A' <= character && character <= 'Z', '0' <= character && character <= '9',
			strings.ContainsRune("._/@", character), i > 0 && (character == '-' || character == '+'):
		default:
			return false
		}
	}
	return true
}

func isCgoDirective(filename, body string) bool {
	var fields []string
	for text := body; text != ""; {
		field := cgoDirectiveField.FindString(text)
		if field == "" {
			break
		}
		fields = append(fields, field)
		text = strings.TrimLeft(text[len(field):], " \t\r")
	}
	if len(fields) == 0 {
		return false
	}
	name, args := fields[0], fields[1:]
	generated := strings.HasPrefix(filepath.Base(filename), "_cgo_")
	if !generated && !(strings.HasPrefix(body, "cgo_import_dynamic ") && len(args) == 3) {
		return false
	}
	symbol := func(arg string) bool { return !strings.ContainsAny(arg, "\",") }
	quoted := func(arg string) bool {
		_, err := strconv.Unquote(arg)
		return strings.HasPrefix(arg, "\"") && err == nil
	}
	switch name {
	case "cgo_import_dynamic":
		switch len(args) {
		case 1:
			return symbol(args[0])
		case 2:
			return symbol(args[0]) && symbol(args[1])
		case 3:
			return symbol(args[0]) && symbol(args[1]) && quoted(args[2]) &&
				(generated || isCgoLibrarySpelling(strings.Trim(args[2], "\"")))
		}
	case "cgo_export_dynamic", "cgo_export_static":
		return (len(args) == 1 || len(args) == 2) && symbol(args[0]) && (len(args) == 1 || symbol(args[1]))
	case "cgo_import_static":
		return len(args) == 1 && symbol(args[0])
	case "cgo_dynamic_linker":
		if len(args) != 1 || !strings.HasPrefix(args[0], "\"") {
			return false
		}
		value, err := strconv.Unquote(args[0])
		return err == nil && !strings.Contains(value, ",")
	case "cgo_ldflag":
		return len(args) == 1 && quoted(args[0])
	case "cgo_unsafe_args":
		verb, _, _ := strings.Cut(body, " ")
		return verb == name
	}
	return false
}

func isRawGoCommentDirective(name string, source, linePrefix []byte, position token.Position, beforePackage bool) bool {
	if bytes.HasPrefix(source, []byte(generateDirective+" ")) || bytes.HasPrefix(source, []byte(generateDirective+"\t")) {
		return len(linePrefix) == 0 && isGenerateCommand(source)
	}
	rawLine, _, _ := bytes.Cut(source, []byte{'\n'})
	comment := strings.TrimSuffix(string(rawLine), "\r")
	body, ok := strings.CutPrefix(comment, "//go:")
	if !ok {
		return false
	}
	switch {
	case constraint.IsGoBuild(comment):
		_, err := constraint.Parse(comment)
		return beforePackage && isBuildHeaderLine(linePrefix, position.Line) && err == nil
	case strings.TrimSpace(comment) == "//go:binary-only-package":
		return beforePackage && isBuildHeaderLine(linePrefix, position.Line) && !strings.HasSuffix(name, "_test.go")
	}
	if len(bytes.Trim(linePrefix, " \t\r")) != 0 {
		return false
	}
	if strings.HasPrefix(body, "cgo_") {
		return isCgoDirective(name, body)
	}

	name, args, _ := strings.Cut(body, " ")
	switch name {
	case "embed":
		directive, ok := ast.ParseDirective(token.NoPos, comment)
		if !ok || directive.Name != "embed" {
			return false
		}
		patterns, err := directive.ParseArgs()
		return err == nil && len(patterns) > 0
	case "linkname", "linknamestd":
		fields := strings.Fields(args)
		return len(fields) == 1 || len(fields) == 2
	case "wasmimport":
		return len(strings.Fields(args)) == 2
	case "wasmexport":
		return len(strings.Fields(args)) == 1
	case "nocheckptr", "noescape", "noinline", "nointerface", "norace", "nosplit",
		"nowritebarrier", "nowritebarrierrec", "yeswritebarrierrec",
		"registerparams", "systemstack", "uintptrescapes", "uintptrkeepalive":
		return true
	}
	return false
}

func isBuildHeaderLine(prefix []byte, line int) bool {
	if line == 1 {
		prefix = bytes.TrimPrefix(prefix, []byte("\uFEFF"))
	}
	return len(bytes.TrimSpace(prefix)) == 0
}

func countCommentLines(name string, src []byte) int {
	file := token.NewFileSet().AddFile(name, -1, len(src))
	var scan scanner.Scanner
	scan.Init(file, src, nil, scanner.ScanComments)
	beforePackage := true
	fixOffsets := sync.OnceValue(func() map[int]bool { return fixInlineCommentOffsets(name, src) })
	count, lastLine := 0, 0
	for {
		pos, tok, lit := scan.Scan()
		switch tok {
		case token.EOF:
			return count
		case token.PACKAGE:
			beforePackage = false
		case token.COMMENT:
			position := file.PositionFor(pos, false)
			linePrefix := src[file.Offset(file.LineStart(position.Line)):position.Offset]
			generator, hasGeneratedPrefix := strings.CutPrefix(lit, "// Code generated ")
			generated := beforePackage && position.Column == 1 &&
				hasGeneratedPrefix && strings.HasSuffix(generator, " DO NOT EDIT.")
			if generated || nolintCommentDirective.MatchString(lit) {
				continue
			}
			switch {
			case strings.HasPrefix(lit, debugDirective+" "), strings.HasPrefix(lit, debugDirective+"\t"):
				if beforePackage && isGoDebugSetting(lit[len(debugDirective)+1:]) {
					continue
				}
			case hasFixInlineAction(lit):
				if fixOffsets()[position.Offset] {
					continue
				}
			case strings.HasPrefix(lit, "//go:"):
				if isRawGoCommentDirective(name, src[position.Offset:], linePrefix, position, beforePackage) {
					continue
				}
			}
			end := position.Line + strings.Count(lit, "\n")
			count += end - max(lastLine, position.Line-1)
			lastLine = end
		}
	}
}

func commentBudgetMismatches(actual, budget map[string]int) []string {
	paths := maps.Clone(budget)
	maps.Copy(paths, actual)
	var issues []string
	for _, name := range slices.Sorted(maps.Keys(paths)) {
		count, limit := actual[name], budget[name]
		switch {
		case count > limit:
			issues = append(issues, fmt.Sprintf("%s has %d comment lines, budget %d: remove comments or express their purpose in code", name, count, limit))
		case count == 0 && limit > 0:
			issues = append(issues, fmt.Sprintf("%s has %d comment lines, budget %d: remove its entry from %s", name, count, limit, commentBudgetPath))
		case count < limit:
			issues = append(issues, fmt.Sprintf("%s has %d comment lines, budget %d: lower its entry in %s to %d", name, count, limit, commentBudgetPath, count))
		}
	}
	return issues
}

func baselineCommentBudget(root, ref string, current map[string]int) (map[string]int, error) {
	if ref == "" {
		ref = "@{upstream}"
	}
	revision, err := commentBudgetGit(root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("cannot resolve comment budget baseline %q: set %s to the base commit: %w", ref, commentBudgetBaseEnv, err)
	}
	base := strings.TrimSpace(string(revision))
	paths, err := commentBudgetGit(root, "ls-tree", "-r", "--name-only", "-z", base)
	if err != nil {
		return nil, err
	}
	baselinePaths := strings.Split(string(paths), "\x00")
	if slices.Contains(baselinePaths, commentBudgetPath) {
		data, err := commentBudgetGit(root, "cat-file", "blob", base+":"+commentBudgetPath)
		if err != nil {
			return nil, err
		}
		return parseCommentBudget(data)
	}
	counts := make(map[string]int)
	for _, name := range baselinePaths {
		if current[name] == 0 {
			continue
		}
		src, err := commentBudgetGit(root, "cat-file", "blob", base+":"+name)
		if err != nil {
			return nil, err
		}
		counts[name] = countCommentLines(name, src)
	}
	return counts, nil
}

func commentBudgetIncreases(base, current map[string]int) []string {
	var issues []string
	for _, name := range slices.Sorted(maps.Keys(current)) {
		if current[name] > base[name] {
			issues = append(issues, fmt.Sprintf("%s raises its comment budget from %d to %d: remove the added comment lines and keep the budget at or below %d", name, base[name], current[name], base[name]))
		}
	}
	return issues
}

func commentBudgetGit(root string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}
