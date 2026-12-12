package conventions

import (
	"path"
	"testing"
)

func TestDecisionReferenceViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "decision-refs")
	docs := requireMarkdownFiles(t, fixture, "README.md", "README.ja.md", "docs", ".agents/skills", "decisions")
	files := syntaxFiles(t, fixture, ".")
	want := map[lintLocation]string{
		{"README.md", 3, ""}:                                "decision 0001 is retired or absent",
		{"README.ja.md", 1, ""}:                             "decision path 0004-retired.md has no current decision",
		{"docs/guide.md", 2, ""}:                            "decision path 0005-missing.md has no current decision",
		{".agents/skills/skill.md", 1, ""}:                  "decision 0004 is retired or absent",
		{path.Join("decisions", "0100-current.md"), 7, ""}:  "decision path 0004-retired.md has no current decision",
		{path.Join("decisions", "0100-current.md"), 10, ""}: "decision path 0004-retired.md has no current decision",
		{path.Join("decisions", "0100-current.md"), 18, ""}: "decision path 0004-retired.md has no current decision",
		{path.Join("decisions", "0100-current.md"), 25, ""}: "decision path 0004-retired.md has no current decision",
		{path.Join("decisions", "0100-current.md"), 27, ""}: "decision path 0006-missing.md has no current decision",
		{"location_test.go", 3, ""}:                         "decision 0001 is retired or absent",
		{"location_windows.go", 4, ""}:                      "decision path 0004-retired.md has no current decision",
	}
	current := readCurrentDecisions(t, fixture)
	expectSourceDiagnostics(t, fixture, want, documentationDiagnostics(t, fixture, docs, files, current.referenceProblems))
}

func TestUndefinedShorthandViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "decision-refs")
	docs := requireMarkdownFiles(t, fixture, "README.md", "docs")
	files := syntaxFiles(t, fixture, ".")
	want := map[lintLocation]string{
		{"README.md", 5, ""}:           "undefined shorthand",
		{"docs/guide.md", 4, ""}:       "undefined shorthand",
		{"location_test.go", 4, ""}:    "undefined shorthand",
		{"location_windows.go", 6, ""}: "undefined shorthand",
		{"location_windows.go", 7, ""}: "undefined shorthand",
	}
	expectSourceDiagnostics(t, fixture, want, documentationDiagnostics(t, fixture, docs, files, shorthandProblems))
}
