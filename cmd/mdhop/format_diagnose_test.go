package main

import (
	"bytes"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
)

func TestPrintDiagnose(t *testing.T) {
	result := &core.DiagnoseResult{
		BasenameConflicts:      []core.BasenameConflict{{Name: "A", Paths: []string{"sub1/A.md", "sub2/A.md"}}},
		AssetBasenameConflicts: []core.BasenameConflict{{Name: "logo.png", Paths: []string{"assets/logo.png", "images/logo.png"}}},
		Phantoms:               []string{"Missing"},
		BrokenAnchors: []core.BrokenAnchor{{
			SourcePath: "notes/Source.md",
			RawLink:    "[[Target#Missing]]",
			TargetPath: "notes/Target.md",
			Fragment:   "Missing",
		}},
	}
	const (
		conflictsText = "basename_conflicts:\n- name: A\n  paths:\n  - sub1/A.md\n  - sub2/A.md\n"
		assetsText    = "asset_basename_conflicts:\n- name: logo.png\n  paths:\n  - assets/logo.png\n  - images/logo.png\n"
		phantomsText  = "phantoms:\n- Missing\n"
		anchorsText   = "broken_anchors:\n- source_path: notes/Source.md\n  raw_link: \"[[Target#Missing]]\"\n" +
			"  target_path: notes/Target.md\n  fragment: Missing\n"
		conflictsJSON = `"basename_conflicts":[{"name":"A","paths":["sub1/A.md","sub2/A.md"]}]`
		assetsJSON    = `"asset_basename_conflicts":[{"name":"logo.png","paths":["assets/logo.png","images/logo.png"]}]`
		phantomsJSON  = `"phantoms":["Missing"]`
		anchorsJSON   = `"broken_anchors":[{"source_path":"notes/Source.md","raw_link":"[[Target#Missing]]","target_path":"notes/Target.md","fragment":"Missing"}]`
	)
	for _, tc := range []struct {
		name     string
		result   *core.DiagnoseResult
		fields   []string
		wantText string
		wantJSON string
	}{
		{"default omits anchors", result, nil, conflictsText + assetsText + phantomsText, "{" + conflictsJSON + "," + assetsJSON + "," + phantomsJSON + "}"},
		{"phantoms only", result, []string{core.FieldDiagnosePhantoms}, phantomsText, "{" + phantomsJSON + "}"},
		{"assets and anchors", result, []string{core.FieldDiagnoseAssetBasenameConflicts, core.FieldDiagnoseAnchors}, assetsText + anchorsText, "{" + assetsJSON + "," + anchorsJSON + "}"},
		{"empty", &core.DiagnoseResult{}, nil, "", `{"basename_conflicts":[],"asset_basename_conflicts":[],"phantoms":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var text bytes.Buffer
			if err := printDiagnoseText(newTextErrorWriter(&text), tc.result, tc.fields); err != nil {
				t.Fatal(err)
			}
			if got := text.String(); got != tc.wantText {
				t.Errorf("text = %q, want %q", got, tc.wantText)
			}
			var js bytes.Buffer
			if err := printDiagnoseJSON(&js, tc.result, tc.fields); err != nil {
				t.Fatal(err)
			}
			assertJSONEqual(t, js.Bytes(), tc.wantJSON)
		})
	}
}
