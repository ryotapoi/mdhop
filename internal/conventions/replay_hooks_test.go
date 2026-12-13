package conventions

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

const replayHookAssignmentMessage = "assigns concurrentIndexReplayHook outside tests: the hook is a test seam and must stay nil in the shipped binary"

func TestConcurrentIndexReplayHooksAssignedOnlyInTests(t *testing.T) {
	for _, violation := range replayHookAssignmentViolations(repositorySources(t)) {
		t.Errorf("%s %s", violation.position, violation.message)
	}
}

func replayHookAssignmentViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") {
			continue
		}
		check := func(expr ast.Expr, object types.Object) {
			if !packageObject(object, corePackage, "ConcurrentIndexReplayPoint") &&
				!packageObject(object, corePackage, "ConcurrentIndexReplayMentionsLinked") {
				return
			}
			violations = append(violations, sourceDiagnostic{
				position: file.fset.Position(expr.Pos()),
				message:  fmt.Sprintf("%s (%s)", replayHookAssignmentMessage, object.Name()),
			})
		}
		for node := range ast.Preorder(file.ast) {
			switch n := node.(type) {
			case *ast.ValueSpec:
				if len(n.Values) > 0 {
					for _, name := range n.Names {
						check(name, file.info.Defs[name])
					}
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					check(lhs, file.object(lhs))
				}
			case *ast.RangeStmt:
				if n.Tok == token.ASSIGN {
					check(n.Key, file.object(n.Key))
					check(n.Value, file.object(n.Value))
				}
			}
		}
	}
	return violations
}

func TestConcurrentIndexReplayHookAssignmentViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "replay-hooks")
	want := map[lintLocation]string{
		{"internal/core/replay.go", 3, ""}:   replayHookAssignmentMessage + " (ConcurrentIndexReplayPoint)",
		{"internal/core/replay.go", 9, ""}:   replayHookAssignmentMessage + " (ConcurrentIndexReplayPoint)",
		{"internal/caller/caller.go", 6, ""}: replayHookAssignmentMessage + " (ConcurrentIndexReplayMentionsLinked)",
		{"internal/caller/caller.go", 7, ""}: replayHookAssignmentMessage + " (ConcurrentIndexReplayMentionsLinked)",
	}
	expectSourceDiagnostics(t, fixture, want, replayHookAssignmentViolations(typedSources(t, fixture, true, "internal")))
}
