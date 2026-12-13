package conventions

import "testing"

func TestDecisionReferenceViolationsForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "decision-refs")
	docs := requireMarkdownFiles(t, fixture, "README.md", "README.ja.md", "docs", ".agents/skills")
	files := syntaxFiles(t, fixture, ".")
	want := map[lintLocation]string{
		{"README.md", 1, ""}:               "decision path " + retiredDecisionDir + "/ was removed",
		{"README.md", 3, ""}:               "decision 0001 was removed",
		{"README.ja.md", 1, ""}:            "decision path " + retiredDecisionDir + "/0004-retired.md was removed",
		{"docs/guide.md", 1, ""}:           "decision path " + retiredDecisionDir + "/0100-current.md was removed",
		{"docs/guide.md", 2, ""}:           "decision path " + retiredDecisionDir + "/0005-missing.md was removed",
		{"docs/guide.md", 7, ""}:           "decision path " + retiredDecisionDir + "/0004-retired.md was removed",
		{"docs/guide.md", 10, ""}:          "decision path " + retiredDecisionDir + "/0006-missing.md was removed",
		{".agents/skills/skill.md", 1, ""}: "decision 0004 was removed",
		{"location_test.go", 3, ""}:        "decision 0001 was removed",
		{"location_windows.go", 3, ""}:     "decision 0100 was removed",
		{"location_windows.go", 4, ""}:     "decision path " + retiredDecisionDir + "/0004-retired.md was removed",
		{"location_windows.go", 9, ""}:     "decision path " + retiredDecisionDir + "/0004-retired.md was removed",
	}
	expectSourceDiagnostics(t, fixture, want, documentationDiagnostics(t, fixture, docs, files, decisionReferenceProblems))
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
