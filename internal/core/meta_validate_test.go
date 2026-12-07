package core

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func setupMetaValidateVault(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_meta_validate")
	buildForQuery(t, vault)
	return vault
}

func setupMetaValidateVaultWithConfig(t *testing.T, config string) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_meta_validate")
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	buildForQuery(t, vault)
	return vault
}

func missingViolationsByKey(result *MetaValidateResult, key string) []string {
	var paths []string
	for _, v := range result.Violations {
		if v.Reason == ReasonMissing && v.Key == key {
			paths = append(paths, v.SourcePath)
		}
	}
	sort.Strings(paths)
	return paths
}

func TestMetaValidate_Required(t *testing.T) {
	vault := setupMetaValidateVault(t)

	result, err := MetaValidate(vault, MetaValidateOptions{Require: []string{"status"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Only missing.md omits status (good/bad_date/bad_enum all declare it).
	// Type/enum checks always run too, so filter to the missing violations.
	var missing []string
	for _, v := range result.Violations {
		if v.Reason != ReasonMissing {
			continue
		}
		if v.Key != "status" {
			t.Errorf("missing key = %s, want status", v.Key)
		}
		if v.Value != "" {
			t.Errorf("missing value = %q, want empty", v.Value)
		}
		if v.Line != 1 {
			t.Errorf("missing line = %d, want 1", v.Line)
		}
		missing = append(missing, v.SourcePath)
	}
	sort.Strings(missing)
	want := []string{"missing.md"}
	if len(missing) != len(want) {
		t.Fatalf("missing = %v, want %v", missing, want)
	}
	for i := range want {
		if missing[i] != want[i] {
			t.Errorf("missing[%d] = %s, want %s", i, missing[i], want[i])
		}
	}
}

func TestMetaValidate_RejectsEmptyRequiredKey(t *testing.T) {
	vault := setupMetaValidateVaultWithConfig(t, "[meta]\n[[meta.profiles]]\nrequire = ['category']\n")

	for _, require := range [][]string{{""}, {"status", ""}} {
		result, err := MetaValidate(vault, MetaValidateOptions{Require: require})
		if err == nil {
			t.Errorf("Require %q: want empty key error", require)
		}
		if result != nil {
			t.Errorf("Require %q: result = %+v, want nil", require, result)
		}
	}
}

func TestMetaValidate_MissingUsesFirstLine(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"Absent.md": "# No frontmatter\n",
		"Empty.md":  "---\nstatus:\n---\n",
		"Null.md":   "---\nstatus: null\n---\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	result, err := MetaValidate(vault, MetaValidateOptions{Require: []string{"status"}})
	if err != nil {
		t.Fatalf("meta-validate: %v", err)
	}
	var missing []MetaViolation
	for _, violation := range result.Violations {
		if violation.Reason == ReasonMissing && violation.Key == "status" {
			missing = append(missing, violation)
		}
	}
	if len(missing) != 3 {
		t.Fatalf("missing violations = %+v, want 3", missing)
	}
	for _, violation := range missing {
		if violation.Line != 1 {
			t.Errorf("missing violation = %+v, want line 1", violation)
		}
	}
}

func TestMetaValidate_TypeAndEnum(t *testing.T) {
	vault := setupMetaValidateVault(t)

	// No --require: type/enum violations come purely from meta.types.
	result, err := MetaValidate(vault, MetaValidateOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	byReason := map[MetaViolationReason]MetaViolation{}
	for _, v := range result.Violations {
		byReason[v.Reason] = v
	}
	if len(result.Violations) != 2 {
		t.Fatalf("violations = %+v, want 2 (one type, one enum)", result.Violations)
	}

	typeV, ok := byReason[ReasonType]
	if !ok {
		t.Fatalf("no type violation in %+v", result.Violations)
	}
	if typeV.SourcePath != "bad_date.md" || typeV.Key != "updated" || typeV.Value != "someday" {
		t.Errorf("type violation = %+v, want bad_date.md/updated/someday", typeV)
	}
	if typeV.Line != 3 {
		t.Errorf("type violation line = %d, want 3", typeV.Line)
	}

	enumV, ok := byReason[ReasonEnum]
	if !ok {
		t.Fatalf("no enum violation in %+v", result.Violations)
	}
	if enumV.SourcePath != "bad_enum.md" || enumV.Key != "severity" || enumV.Value != "urgent" {
		t.Errorf("enum violation = %+v, want bad_enum.md/severity/urgent", enumV)
	}
	if enumV.Line != 3 {
		t.Errorf("enum violation line = %d, want 3", enumV.Line)
	}
}

func TestMetaValidate_InvalidListValues(t *testing.T) {
	tests := []struct {
		name   string
		config string
		note   string
		want   []MetaViolation
	}{
		{
			name:   "flow enum",
			config: "[meta]\n[meta.types]\n[meta.types.priority]\nordered = ['low', 'high']\n",
			note:   "---\npriority: [bad, worse]\n---\n",
			want: []MetaViolation{
				{SourcePath: "note.md", Key: "priority", Value: "bad", Line: 2, Reason: ReasonEnum},
				{SourcePath: "note.md", Key: "priority", Value: "worse", Line: 2, Reason: ReasonEnum},
			},
		},
		{
			name:   "block type",
			config: "[meta]\n[meta.types]\npriority = 'number'\n",
			note:   "---\npriority:\n  - bad\n  - worse\n---\n",
			want: []MetaViolation{
				{SourcePath: "note.md", Key: "priority", Value: "bad", Line: 3, Reason: ReasonType},
				{SourcePath: "note.md", Key: "priority", Value: "worse", Line: 4, Reason: ReasonType},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := t.TempDir()
			for path, content := range map[string]string{"mdhop.toml": tt.config, "note.md": tt.note} {
				if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			buildForQuery(t, vault)
			result, err := MetaValidate(vault, MetaValidateOptions{})
			if err != nil {
				t.Fatalf("meta-validate: %v", err)
			}
			if len(result.Violations) != len(tt.want) {
				t.Fatalf("violations = %+v, want %+v", result.Violations, tt.want)
			}
			for i, want := range tt.want {
				if got := result.Violations[i]; got != want {
					t.Errorf("violation[%d] = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

func TestMetaValidate_DuplicateRequiredKey(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "note.md"), []byte("# No frontmatter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildForQuery(t, vault)
	result, err := MetaValidate(vault, MetaValidateOptions{Require: []string{"status", "status"}})
	if err != nil {
		t.Fatalf("meta-validate: %v", err)
	}
	want := MetaViolation{SourcePath: "note.md", Key: "status", Line: 1, Reason: ReasonMissing}
	if len(result.Violations) != 1 || result.Violations[0] != want {
		t.Fatalf("violations = %+v, want [%+v]", result.Violations, want)
	}
}

func TestMetaValidate_NothingToCheck(t *testing.T) {
	// A vault with no meta.types and no --require has nothing to validate.
	vault := copyVaultForQuery(t, "vault_build_basic")
	buildForQuery(t, vault)
	if _, err := MetaValidate(vault, MetaValidateOptions{}); err == nil {
		t.Fatal("expected error when no --require and no meta.types")
	} else if strings.HasPrefix(err.Error(), "meta-validate:") {
		t.Errorf("error = %q, must not include command prefix", err.Error())
	}
}

func TestMetaValidate_PathFilter(t *testing.T) {
	vault := setupMetaValidateVault(t)

	// Restrict to bad_enum.md → only its enum violation remains.
	result, err := MetaValidate(vault, MetaValidateOptions{Path: []string{"bad_enum.md"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Violations) != 1 {
		t.Fatalf("violations = %+v, want 1", result.Violations)
	}
	if result.Violations[0].Reason != ReasonEnum || result.Violations[0].SourcePath != "bad_enum.md" {
		t.Errorf("violation = %+v, want enum on bad_enum.md", result.Violations[0])
	}
}

func TestMetaValidate_ProfileRequirePath(t *testing.T) {
	vault := setupMetaValidateVaultWithConfig(t, "[meta]\n[[meta.profiles]]\npath = 'media/*'\nrequire = ['isbn']\n")

	result, err := MetaValidate(vault, MetaValidateOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := missingViolationsByKey(result, "isbn")
	want := []string{"media/book.md"}
	if len(got) != len(want) {
		t.Fatalf("missing isbn = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("missing isbn[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestMetaValidate_ProfileRequirePathCombinesWithCLIPathFilters(t *testing.T) {
	vault := setupMetaValidateVaultWithConfig(t, "[meta]\n[[meta.profiles]]\npath = 'media/*'\nrequire = ['isbn']\n")

	tests := []struct {
		name string
		opts MetaValidateOptions
	}{
		{
			name: "cli path excludes profile path",
			opts: MetaValidateOptions{Path: []string{"bad_date.md"}},
		},
		{
			name: "cli exclude removes matching profile note",
			opts: MetaValidateOptions{Exclude: []string{"media/book.md"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := MetaValidate(vault, tt.opts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := missingViolationsByKey(result, "isbn"); len(got) != 0 {
				t.Fatalf("missing isbn = %v, want none", got)
			}
		})
	}
}

func TestMetaValidate_ProfileRequireAllNotes(t *testing.T) {
	vault := setupMetaValidateVaultWithConfig(t, "[meta]\n[[meta.profiles]]\nrequire = ['category']\n")

	result, err := MetaValidate(vault, MetaValidateOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := missingViolationsByKey(result, "category")
	want := []string{
		"bad_date.md",
		"bad_enum.md",
		"good.md",
		"media/book.md",
		"media/essay.md",
		"missing.md",
	}
	if len(got) != len(want) {
		t.Fatalf("missing category = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("missing category[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestMetaValidate_CLIRequireOverridesProfileRequire(t *testing.T) {
	vault := setupMetaValidateVaultWithConfig(t, "[meta]\n[[meta.profiles]]\nrequire = ['category']\n\n[meta.types]\nupdated = 'date'\n")

	result, err := MetaValidate(vault, MetaValidateOptions{Require: []string{"status"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := missingViolationsByKey(result, "status")
	want := []string{"missing.md"}
	if len(got) != len(want) {
		t.Fatalf("missing status = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("missing status[%d] = %s, want %s", i, got[i], want[i])
		}
	}
	if got := missingViolationsByKey(result, "category"); len(got) != 0 {
		t.Fatalf("missing category = %v, want none because explicit --require replaces profiles", got)
	}

	var hasTypeViolation bool
	for _, v := range result.Violations {
		if v.Reason == ReasonType && v.Key == "updated" && v.SourcePath == "bad_date.md" && v.Value == "someday" {
			hasTypeViolation = true
			break
		}
	}
	if !hasTypeViolation {
		t.Fatalf("violations = %+v, want updated type violation to still run with explicit --require", result.Violations)
	}
}
