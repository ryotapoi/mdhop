package core

import (
	"fmt"
	"slices"
	"testing"
)

func TestMetaDiagnosticKeySelection(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"a.md": `---
unrelated: ./missing.md
z:
  - ./late.md
  - ./early.md
  - ./early.md
"雪'key": ./snow.md
---
`,
		"b.md": `---
"雪'key": ./wintry.md
z: ./another.md
unrelated: ./missing.md
---
`,
		"mdhop.toml": `
[meta.types]
z = 'number'
"雪'key" = { ordered = ['present'] }
unrelated = 'string'

[[meta.profiles]]
require = ['mandatory']
`,
	})

	t.Run("meta-check", func(t *testing.T) {
		got, err := MetaCheck(vault, MetaCheckOptions{Keys: []string{"雪'key", "z", "z"}, Kind: MetaKindPath})
		if err != nil {
			t.Fatal(err)
		}
		want := []MetaIssue{
			{SourcePath: "a.md", Key: "z", Value: "./early.md", Line: 5, Reason: ReasonNotFound},
			{SourcePath: "a.md", Key: "z", Value: "./early.md", Line: 6, Reason: ReasonNotFound},
			{SourcePath: "a.md", Key: "z", Value: "./late.md", Line: 4, Reason: ReasonNotFound},
			{SourcePath: "a.md", Key: "雪'key", Value: "./snow.md", Line: 7, Reason: ReasonNotFound},
			{SourcePath: "b.md", Key: "z", Value: "./another.md", Line: 3, Reason: ReasonNotFound},
			{SourcePath: "b.md", Key: "雪'key", Value: "./wintry.md", Line: 2, Reason: ReasonNotFound},
		}
		if !slices.Equal(got.Issues, want) {
			t.Errorf("issues = %+v, want %+v", got.Issues, want)
		}
	})

	t.Run("meta-validate", func(t *testing.T) {
		got, err := MetaValidate(vault, MetaValidateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want := []MetaViolation{
			{SourcePath: "a.md", Key: "mandatory", Line: 1, Reason: ReasonMissing},
			{SourcePath: "b.md", Key: "mandatory", Line: 1, Reason: ReasonMissing},
			{SourcePath: "a.md", Key: "z", Value: "./early.md", Line: 5, Reason: ReasonType},
			{SourcePath: "a.md", Key: "z", Value: "./early.md", Line: 6, Reason: ReasonType},
			{SourcePath: "a.md", Key: "z", Value: "./late.md", Line: 4, Reason: ReasonType},
			{SourcePath: "a.md", Key: "雪'key", Value: "./snow.md", Line: 7, Reason: ReasonEnum},
			{SourcePath: "b.md", Key: "z", Value: "./another.md", Line: 3, Reason: ReasonType},
			{SourcePath: "b.md", Key: "雪'key", Value: "./wintry.md", Line: 2, Reason: ReasonEnum},
		}
		if !slices.Equal(got.Violations, want) {
			t.Errorf("violations = %+v, want %+v", got.Violations, want)
		}
	})
}

func TestMetaCheckKeySelectionAcceptsManyByteExactKeys(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"keep.md": `---
"": ./empty.md
"prefix\0select": ./selected.md
"prefix\0ignore": ./ignored.md
"�": ./replacement.md
---
`,
	})
	const count = 33_000
	keys := make([]string, 0, count+4)
	for i := range count {
		keys = append(keys, fmt.Sprintf("absent-%d", i))
	}
	keys = append(keys, "", "prefix\x00select", "prefix\x00select", "\xff")
	opts := MetaCheckOptions{
		Keys:    keys,
		Kind:    MetaKindPath,
		Path:    append(slices.Repeat([]string{"unused*"}, 990), "keep.md"),
		Exclude: slices.Repeat([]string{"never*"}, 990),
	}
	got, err := MetaCheck(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []MetaIssue{
		{SourcePath: "keep.md", Key: "", Value: "./empty.md", Line: 2, Reason: ReasonNotFound},
		{SourcePath: "keep.md", Key: "prefix\x00select", Value: "./selected.md", Line: 3, Reason: ReasonNotFound},
	}
	if !slices.Equal(got.Issues, want) {
		t.Errorf("issues = %+v, want %+v", got.Issues, want)
	}
}

func TestMetaDiagnosticKeySelectionAtGlobLimit(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"a.md":       "---\nref:\n  - ./z-missing.md\n  - ./a-missing.md\n---\n",
		"b.md":       "---\nref: ./b-missing.md\n---\n",
		"ignored.md": "---\nref: ./excluded-missing.md\n---\n",
		"mdhop.toml": "[meta.types]\nref = 'number'\n",
	})
	wantIssues := []MetaIssue{
		{SourcePath: "a.md", Key: "ref", Value: "./a-missing.md", Line: 4, Reason: ReasonNotFound},
		{SourcePath: "a.md", Key: "ref", Value: "./z-missing.md", Line: 3, Reason: ReasonNotFound},
		{SourcePath: "b.md", Key: "ref", Value: "./b-missing.md", Line: 2, Reason: ReasonNotFound},
	}
	wantViolations := []MetaViolation{
		{SourcePath: "a.md", Key: "ref", Value: "./a-missing.md", Line: 4, Reason: ReasonType},
		{SourcePath: "a.md", Key: "ref", Value: "./z-missing.md", Line: 3, Reason: ReasonType},
		{SourcePath: "b.md", Key: "ref", Value: "./b-missing.md", Line: 2, Reason: ReasonType},
	}
	for _, tt := range []struct {
		name    string
		path    []string
		exclude []string
	}{
		{name: "include", path: append(slices.Repeat([]string{"unused*"}, 994), "a.md", "b.md")},
		{name: "exclude", exclude: append(slices.Repeat([]string{"unused*"}, 993), "ignored.md")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checked, err := MetaCheck(vault, MetaCheckOptions{Keys: []string{"ref"}, Kind: MetaKindPath, Path: tt.path, Exclude: tt.exclude})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(checked.Issues, wantIssues) {
				t.Errorf("issues = %+v, want %+v", checked.Issues, wantIssues)
			}
			validated, err := MetaValidate(vault, MetaValidateOptions{Path: tt.path, Exclude: tt.exclude})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(validated.Violations, wantViolations) {
				t.Errorf("violations = %+v, want %+v", validated.Violations, wantViolations)
			}
		})
	}
}
