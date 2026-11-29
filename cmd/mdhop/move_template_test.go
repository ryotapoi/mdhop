package main

import (
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
)

func TestPrintMoveTemplateResult(t *testing.T) {
	rewritten := []core.RewrittenLink{{File: "Index.md", OldLink: "[[src/A.md]]", NewLink: "[[archive/A]]"}}
	single := &core.MoveDirResult{Moved: []core.MovedFile{{From: "src/A.md", To: "archive/A.md"}}, Rewritten: rewritten}
	directory := &core.MoveDirResult{Moved: []core.MovedFile{{From: "src/A.md", To: "archive/A.md"}, {From: "src/B.md", To: "archive/B.md"}}, Rewritten: rewritten}
	const rewrittenText = "rewritten:\n- file: Index.md\n  old: \"[[src/A.md]]\"\n  new: \"[[archive/A]]\"\n"
	const rewrittenJSONText = `"rewritten":[{"file":"Index.md","old":"[[src/A.md]]","new":"[[archive/A]]"}]`
	for _, tc := range []struct {
		name, format string
		isDir        bool
		result       *core.MoveDirResult
		want         string
	}{
		{"single text", "text", false, single, "from: src/A.md\nto: archive/A.md\n" + rewrittenText},
		{"single json", "json", false, single, `{"from":"src/A.md","to":"archive/A.md",` + rewrittenJSONText + `}`},
		{"directory text", "text", true, directory, "moved:\n- from: src/A.md\n  to: archive/A.md\n- from: src/B.md\n  to: archive/B.md\n" + rewrittenText},
		{"directory json", "json", true, directory, `{"moved":[{"from":"src/A.md","to":"archive/A.md"},{"from":"src/B.md","to":"archive/B.md"}],` + rewrittenJSONText + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := captureStdout(t, func() error { return printMoveTemplateResult(tc.format, tc.isDir, tc.result) })
			if tc.format == "json" {
				assertJSONEqual(t, []byte(out), tc.want)
			} else if out != tc.want {
				t.Fatalf("text = %q, want %q", out, tc.want)
			}
		})
	}
}

func TestMoveTemplateOutputSingleCount(t *testing.T) {
	result := &core.MoveDirResult{Moved: []core.MovedFile{{From: "A.md", To: "actual/A.md"}}}
	out := captureStdout(t, func() error { return printMoveTemplateResult("json", false, result) })
	assertJSONEqual(t, []byte(out), `{"from":"A.md","to":"actual/A.md","rewritten":[]}`)
	for _, moved := range [][]core.MovedFile{nil, {{From: "A.md"}, {From: "B.md"}}} {
		result.Moved = moved
		if err := printMoveTemplateResult("json", false, result); err == nil || !strings.Contains(err.Error(), "expected one --to-template move") {
			t.Fatalf("expected execution count error, got %v", err)
		}
	}
}
