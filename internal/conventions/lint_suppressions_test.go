package conventions

import (
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var lintNamesPattern = regexp.MustCompile(`^[\w-]+\s*(,\s*[\w-]+\s*)*$`)

type lintDirective struct {
	comment  *ast.Comment
	group    *ast.CommentGroup
	linters  []string
	valid    bool
	guardErr string
}

func (f sourceFile) lintDirectives() []lintDirective {
	var directives []lintDirective
	for _, group := range f.ast.Comments {
		for _, comment := range group.List {
			text, ok := strings.CutPrefix(strings.TrimLeft(comment.Text, "/ "), "nolint")
			if !ok || (text != "" && text[0] != ':' && text[0] != ' ') {
				continue
			}
			list, specific := strings.CutPrefix(text, ":")
			names, reason, _ := strings.Cut(list, "//")
			names = strings.TrimSpace(names)
			linters := strings.Split(strings.ToLower(names), ",")
			for i := range linters {
				linters[i] = strings.TrimSpace(linters[i])
			}
			directive := lintDirective{comment: comment, group: group, linters: linters}
			switch {
			case specific && slices.Contains(linters, "nolintlint"):
				directive.guardErr = "nolint directives must not disable nolintlint"
			case strings.HasPrefix(strings.TrimLeft(strings.TrimPrefix(comment.Text, "//"), " "), "/"):
				directive.guardErr = "write nolint directly after // so nolintlint can check it"
			}
			directive.valid = directive.guardErr == "" && strings.HasPrefix(comment.Text, "//nolint:") &&
				!slices.Contains(linters, "all") && lintNamesPattern.MatchString(names) && strings.TrimSpace(reason) != ""
			directives = append(directives, directive)
		}
	}
	return directives
}

func TestLintSuppressionGuard(t *testing.T) {
	root := repoRoot(t)
	files := append(goFilesAt(t, root, "cmd", true), goFilesAt(t, root, "internal", true)...)
	for _, violation := range lintSuppressionGuardViolations(files) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}

func lintSuppressionGuardViolations(files []sourceFile) []sourceBoundaryViolation {
	var violations []sourceBoundaryViolation
	for _, file := range files {
		for _, directive := range file.lintDirectives() {
			if directive.guardErr != "" {
				violations = append(violations, sourceBoundaryViolation{
					position: file.fset.Position(directive.comment.Pos()),
					message:  directive.guardErr,
					linter:   "suppression guard",
				})
			}
		}
	}
	return violations
}

type lintSuppressionRange struct {
	linters []string
	start   token.Position
	endLine int
}

func (f sourceFile) lintSuppressionRanges() []lintSuppressionRange {
	var ranges []lintSuppressionRange
	for _, directive := range f.lintDirectives() {
		if directive.valid {
			ranges = append(ranges, lintSuppressionRange{
				linters: directive.linters,
				start:   f.fset.Position(directive.group.Pos()),
				endLine: f.fset.Position(directive.group.End()).Line,
			})
		}
	}
	if len(ranges) == 0 {
		return nil
	}
	// Like golangci-lint, extend a standalone directive to the following AST node at the same indentation.
	commentRanges := slices.Clone(ranges)
	ast.Inspect(f.ast, func(node ast.Node) bool {
		if node == nil {
			return true
		}
		start := f.fset.Position(node.Pos())
		for _, suppression := range commentRanges {
			if suppression.endLine+1 == start.Line && suppression.start.Column == start.Column {
				suppression.endLine = f.fset.Position(node.End()).Line
				ranges = append(ranges, suppression)
				break
			}
		}
		return true
	})
	return ranges
}

func (v sourceBoundaryViolation) suppressedBy(ranges []lintSuppressionRange) bool {
	for _, suppression := range ranges {
		if suppression.start.Line <= v.position.Line && v.position.Line <= suppression.endLine &&
			slices.Contains(suppression.linters, v.linter) {
			return true
		}
	}
	return false
}
