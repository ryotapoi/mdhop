package core

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestScanMetaTypesResolvesNFCPathToNFDPath(t *testing.T) {
	vault := t.TempDir()
	nfdPath := "Cafe\u0301.md"
	if err := os.WriteFile(filepath.Join(vault, nfdPath), []byte("---\ncreated: 2024-01-15\n---\n# Cafe\n"), 0o644); err != nil {
		t.Fatalf("write NFD note: %v", err)
	}

	inferred, err := scanMetaTypes(vault, Config{})
	if err != nil {
		t.Fatalf("scanMetaTypes: %v", err)
	}
	got, ok := inferred["created"]
	if !ok {
		t.Fatalf("created not inferred; got %+v", inferred)
	}
	if got.InferredType != MetaTypeDate {
		t.Fatalf("created type = %q, want %q", got.InferredType, MetaTypeDate)
	}
}

func TestInferType(t *testing.T) {
	t.Run("all dates", func(t *testing.T) {
		stats := &keyStats{total: 5, dateMatch: 5, samples: []string{"2024-01-01", "2024-03-20"}}
		got := inferType("created", stats)
		if got.InferredType != MetaTypeDate {
			t.Errorf("got %q, want date", got.InferredType)
		}
		if got.TotalValues != 5 || got.MatchCount != 5 {
			t.Errorf("counts: total=%d match=%d", got.TotalValues, got.MatchCount)
		}
	})

	t.Run("all numbers", func(t *testing.T) {
		stats := &keyStats{total: 10, numberMatch: 10, samples: []string{"1", "42"}}
		got := inferType("priority", stats)
		if got.InferredType != MetaTypeNumber {
			t.Errorf("got %q, want number", got.InferredType)
		}
	})

	t.Run("all semver", func(t *testing.T) {
		stats := &keyStats{total: 3, semverMatch: 3, samples: []string{"1.2.3", "v2.0.0"}}
		got := inferType("version", stats)
		if got.InferredType != MetaTypeSemver {
			t.Errorf("got %q, want semver", got.InferredType)
		}
	})

	t.Run("threshold 80 percent date", func(t *testing.T) {
		// 8/10 = 80% → date
		stats := &keyStats{total: 10, dateMatch: 8, samples: []string{"2024-01-01"}}
		got := inferType("date", stats)
		if got.InferredType != MetaTypeDate {
			t.Errorf("got %q, want date", got.InferredType)
		}
	})

	t.Run("below threshold falls to string", func(t *testing.T) {
		// 7/10 = 70% → string
		stats := &keyStats{total: 10, dateMatch: 7, samples: []string{"2024-01-01"}}
		got := inferType("date", stats)
		if got.InferredType != MetaTypeString {
			t.Errorf("got %q, want string", got.InferredType)
		}
	})

	t.Run("mixed types uses best match", func(t *testing.T) {
		// number: 9/10, date: 2/10 → number wins
		stats := &keyStats{total: 10, dateMatch: 2, numberMatch: 9, samples: []string{"42"}}
		got := inferType("val", stats)
		if got.InferredType != MetaTypeNumber {
			t.Errorf("got %q, want number", got.InferredType)
		}
	})

	t.Run("empty values excluded from denominator", func(t *testing.T) {
		// total=0 (all empty) → string
		stats := &keyStats{total: 0}
		got := inferType("empty", stats)
		if got.InferredType != MetaTypeString {
			t.Errorf("got %q, want string", got.InferredType)
		}
	})

	t.Run("low cardinality noted", func(t *testing.T) {
		unique := map[string]struct{}{
			"draft": {}, "review": {}, "done": {},
		}
		stats := &keyStats{
			total: 10, uniqueSet: unique, uniqueCount: 3,
			samples: []string{"draft", "review", "done"},
		}
		got := inferType("status", stats)
		if got.InferredType != MetaTypeString {
			t.Errorf("got %q, want string", got.InferredType)
		}
		if got.UniqueCount != 3 {
			t.Errorf("unique count: got %d, want 3", got.UniqueCount)
		}
		sort.Strings(got.UniqueValues)
		if len(got.UniqueValues) != 3 || got.UniqueValues[0] != "done" {
			t.Errorf("unique values: %v", got.UniqueValues)
		}
	})

	t.Run("high cardinality unique values nil", func(t *testing.T) {
		stats := &keyStats{
			total: 25, uniqueCount: -1,
			samples: []string{"a"},
		}
		got := inferType("title", stats)
		if got.UniqueValues != nil {
			t.Errorf("expected nil unique values for high cardinality")
		}
		if got.UniqueCount != -1 {
			t.Errorf("unique count: got %d, want -1", got.UniqueCount)
		}
	})

}

func TestScanMetaTypes(t *testing.T) {
	vault := copyVault(t, "vault_init_meta")

	cfg, err := LoadConfig(vault)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	inferred, err := scanMetaTypes(vault, cfg)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	// tags and aliases should be skipped
	if _, ok := inferred["tags"]; ok {
		t.Error("tags should be skipped")
	}
	if _, ok := inferred["aliases"]; ok {
		t.Error("aliases should be skipped")
	}

	// created: 3 dates + 1 non-date = 75% → string (below 80%)
	if im, ok := inferred["created"]; !ok {
		t.Error("missing created")
	} else {
		if im.TotalValues != 4 {
			t.Errorf("created total: %d", im.TotalValues)
		}
		if im.InferredType != MetaTypeString {
			t.Errorf("created type: %q (3/4 = 75%% < 80%%)", im.InferredType)
		}
	}

	// priority: all numbers
	if im, ok := inferred["priority"]; !ok {
		t.Error("missing priority")
	} else if im.InferredType != MetaTypeNumber {
		t.Errorf("priority type: %q, want number", im.InferredType)
	}

	// version: 3 files have version → all semver
	if im, ok := inferred["version"]; !ok {
		t.Error("missing version")
	} else if im.InferredType != MetaTypeSemver {
		t.Errorf("version type: %q, want semver", im.InferredType)
	}

	// status: should be string with low cardinality
	if im, ok := inferred["status"]; !ok {
		t.Error("missing status")
	} else {
		if im.InferredType != MetaTypeString {
			t.Errorf("status type: %q, want string", im.InferredType)
		}
		if im.UniqueCount > orderedMaxCardinality {
			t.Errorf("status should have low cardinality, got %d", im.UniqueCount)
		}
		if len(im.UniqueValues) == 0 {
			t.Error("status should have unique values listed")
		}
	}

	// title: should exist
	if _, ok := inferred["title"]; !ok {
		t.Error("missing title")
	}
}

func TestGenerateMetaTOML(t *testing.T) {
	t.Run("preset only with comments", func(t *testing.T) {
		types := map[string]MetaTypeInfo{
			"created":  {Name: MetaTypeDate},
			"priority": {Name: MetaTypeNumber},
		}
		out, err := generateMetaTOML(nil, types, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		if !strings.Contains(s, "created = 'date'") {
			t.Errorf("missing created: date in:\n%s", s)
		}
		if !strings.Contains(s, "priority = 'number'") {
			t.Errorf("missing priority: number in:\n%s", s)
		}
		// Should have preset comment
		if !strings.Contains(s, "# preset") {
			t.Errorf("missing preset comment in:\n%s", s)
		}
	})

	t.Run("scan inferred with comments", func(t *testing.T) {
		types := map[string]MetaTypeInfo{
			"created": {Name: MetaTypeDate},
		}
		inferred := map[string]InferredMeta{
			"created": {
				Key: "created", InferredType: MetaTypeDate,
				TotalValues: 15, MatchCount: 15,
				SampleValues: []string{"2024-01-15", "2024-03-20"},
			},
		}
		out, err := generateMetaTOML(nil, types, inferred, false)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		if !strings.Contains(s, "inferred: date") {
			t.Errorf("missing inferred comment in:\n%s", s)
		}
		if !strings.Contains(s, "15/15") {
			t.Errorf("missing count in:\n%s", s)
		}
	})

	t.Run("ordered candidate comment", func(t *testing.T) {
		types := map[string]MetaTypeInfo{
			"status": {Name: MetaTypeString},
		}
		inferred := map[string]InferredMeta{
			"status": {
				Key: "status", InferredType: MetaTypeString,
				TotalValues: 10, MatchCount: 0,
				SampleValues: []string{"draft", "review", "done"},
				UniqueValues: []string{"done", "draft", "review"},
				UniqueCount:  3,
			},
		}
		out, err := generateMetaTOML(nil, types, inferred, false)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		if !strings.Contains(s, `# string (3 unique values: "done", "draft", "review")`) {
			t.Errorf("missing list of unique values in:\n%s", s)
		}
		if !strings.Contains(s, "consider:") {
			t.Errorf("missing ordered candidate comment in:\n%s", s)
		}
		if !strings.Contains(s, "ordered =") {
			t.Errorf("missing ordered suggestion in:\n%s", s)
		}
	})

	t.Run("no-comment mode", func(t *testing.T) {
		types := map[string]MetaTypeInfo{
			"created": {Name: MetaTypeDate},
		}
		inferred := map[string]InferredMeta{
			"created": {
				Key: "created", InferredType: MetaTypeDate,
				TotalValues: 15, MatchCount: 15,
				SampleValues: []string{"2024-01-15"},
			},
		}
		out, err := generateMetaTOML(nil, types, inferred, true)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		if strings.Contains(s, "#") {
			t.Errorf("no-comment mode should have no comments:\n%s", s)
		}
	})

	t.Run("comments describe only new declarations", func(t *testing.T) {
		existing := []byte("[meta.types]\nabsent = 'number'\nold = 'date'\n")
		types := map[string]MetaTypeInfo{
			"created":  {Name: MetaTypeDate},
			"priority": {Name: MetaTypeNumber},
			"absent":   {Name: MetaTypeNumber},
			"old":      {Name: MetaTypeDate},
		}
		inferred := map[string]InferredMeta{
			"priority": {Key: "priority", InferredType: MetaTypeNumber, TotalValues: 6, MatchCount: 6},
			"old":      {Key: "old", InferredType: MetaTypeNumber, TotalValues: 5, MatchCount: 5},
		}
		out, err := generateMetaTOML(existing, types, inferred, false)
		if err != nil {
			t.Fatal(err)
		}
		want := `[meta.types]
# preset
created = 'date'
# inferred: number (6/6 values)
priority = 'number'
absent = 'number'
old = 'date'
`
		if !strings.HasSuffix(out, want) {
			t.Errorf("generated types:\n%s\nwant:\n%s", out, want)
		}
	})

	t.Run("round trip through LoadConfig", func(t *testing.T) {
		types := map[string]MetaTypeInfo{
			"created":    {Name: MetaTypeDate},
			"priority":   {Name: MetaTypeNumber},
			"version":    {Name: MetaTypeSemver},
			"dot.key":    {Name: MetaTypeDate},
			"space key":  {Name: MetaTypeOrdered, OrderedValues: []string{"low", "quote\"", "line\nbreak", "back\\slash"}},
			"quote\"key": {Name: MetaTypeString},
		}
		out, err := generateMetaTOML(nil, types, nil, true)
		if err != nil {
			t.Fatal(err)
		}

		// Write to temp file and load
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(out), 0644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(dir)
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if cfg.Meta.Types["created"].Name != MetaTypeDate {
			t.Errorf("created: %v", cfg.Meta.Types["created"])
		}
		if cfg.Meta.Types["priority"].Name != MetaTypeNumber {
			t.Errorf("priority: %v", cfg.Meta.Types["priority"])
		}
		if cfg.Meta.Types["version"].Name != MetaTypeSemver {
			t.Errorf("version: %v", cfg.Meta.Types["version"])
		}
		if !reflect.DeepEqual(types, cfg.Meta.Types) {
			t.Errorf("types changed: got %+v, want %+v", cfg.Meta.Types, types)
		}
	})
}

func TestMergeIntoExistingTOML(t *testing.T) {
	t.Run("creates meta section if absent", func(t *testing.T) {
		existing := []byte("[build]\nexclude_paths = ['templates/*']\n")
		newTypes := map[string]MetaTypeInfo{
			"created": {Name: MetaTypeDate},
		}
		out, err := generateMetaTOML(existing, newTypes, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		if !strings.Contains(s, "[meta.types]") {
			t.Errorf("meta section missing:\n%s", s)
		}
		if !strings.Contains(s, "created = 'date'") {
			t.Errorf("created not added:\n%s", s)
		}
	})
}

func TestInitMeta(t *testing.T) {
	t.Run("round trip existing empty types", func(t *testing.T) {
		dir := t.TempDir()
		configPath := filepath.Join(dir, "mdhop.toml")
		existing := "[build]\nexclude_paths = ['templates/*']\n\n[meta]\n[meta.types]\n"
		if err := os.WriteFile(configPath, []byte(existing), 0644); err != nil {
			t.Fatal(err)
		}
		result, err := InitMeta(dir, InitMetaOptions{Preset: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Added) != 15 {
			t.Fatalf("expected 15 added, got %d", len(result.Added))
		}
		if err := os.WriteFile(configPath, []byte(result.TOML), 0644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(dir)
		if err != nil {
			t.Fatalf("LoadConfig round-trip: %v", err)
		}
		if len(cfg.Meta.Types) != len(result.Added) {
			t.Fatalf("persisted %d types, reported %d added", len(cfg.Meta.Types), len(result.Added))
		}
		for _, preset := range presetMetaTypes() {
			if got := cfg.Meta.Types[preset.Key].Name; got != preset.Info.Name {
				t.Errorf("%s: got %q, want %q", preset.Key, got, preset.Info.Name)
			}
		}
		if len(cfg.Build.ExcludePaths) != 1 || cfg.Build.ExcludePaths[0] != "templates/*" {
			t.Errorf("build exclude paths lost: %v", cfg.Build.ExcludePaths)
		}
	})

	t.Run("scan only", func(t *testing.T) {
		vault := copyVault(t, "vault_init_meta")
		result, err := InitMeta(vault, InitMetaOptions{Scan: true})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.TOML, "priority = 'number'") {
			t.Errorf("missing scanned key in:\n%s", result.TOML)
		}
		// created: 3/4 = 75% < 80% → string
		if !strings.Contains(result.TOML, "created = 'string'") {
			t.Errorf("created should be string (below threshold) in:\n%s", result.TOML)
		}
		if len(result.Inferred) == 0 {
			t.Error("expected inferred results")
		}
	})

	t.Run("combined preset and scan", func(t *testing.T) {
		vault := copyVault(t, "vault_init_meta")
		result, err := InitMeta(vault, InitMetaOptions{Preset: true, Scan: true})
		if err != nil {
			t.Fatal(err)
		}
		// Scan result should be present
		if !strings.Contains(result.TOML, "priority = 'number'") {
			t.Errorf("missing scanned key in:\n%s", result.TOML)
		}
		// Preset-only keys (not in vault) should also be present
		if !strings.Contains(result.TOML, "deadline = 'date'") {
			t.Errorf("missing preset-only key in:\n%s", result.TOML)
		}
	})

	t.Run("merge with existing config", func(t *testing.T) {
		vault := copyVault(t, "vault_init_meta")
		// Write existing config
		existing := "[build]\nexclude_paths = ['templates/*']\n\n[meta]\n[meta.types]\npriority = 'string'\n"
		if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte(existing), 0644); err != nil {
			t.Fatal(err)
		}
		result, err := InitMeta(vault, InitMetaOptions{Preset: true})
		if err != nil {
			t.Fatal(err)
		}
		// priority should be skipped (existing)
		found := false
		for _, k := range result.Skipped {
			if k == "priority" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("priority should be skipped, skipped=%v", result.Skipped)
		}
		// The existing type wins over the preset number type.
		if !strings.Contains(result.TOML, "priority = 'string'") || strings.Contains(result.TOML, "priority = 'number'") {
			t.Errorf("existing priority type not preserved:\n%s", result.TOML)
		}
		// build section preserved
		if !strings.Contains(result.TOML, "exclude_paths") {
			t.Errorf("build section lost:\n%s", result.TOML)
		}
	})

	t.Run("neither preset nor scan", func(t *testing.T) {
		dir := t.TempDir()
		_, err := InitMeta(dir, InitMetaOptions{})
		if err == nil {
			t.Error("expected error when neither --preset nor --scan")
		}
	})

	t.Run("vault not found", func(t *testing.T) {
		_, err := InitMeta("/nonexistent/vault/path", InitMetaOptions{Preset: true})
		if err == nil {
			t.Error("expected error for nonexistent vault")
		}
	})

}

func TestInitMetaTOMLRoundTrip(t *testing.T) {
	for _, via := range []string{"", "[query.via]\nexclude = {}\n", "[query.via.exclude]\n"} {
		t.Run(via, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "mdhop.toml")
			existing := `[build]
exclude_paths = ['templates/*']
[exclude]
paths = ['archive/*']
tags = ['private']
[query.hide]
paths = ['hidden/*']
[query.via.include]
tags = ['topic']
` + via + `
[meta]
link_keys = ['related']
[[meta.profiles]]
path = 'notes/*'
require = ['status']
[meta.types]
"date.key" = 'date'
"space key" = { ordered = ['low', 'quote"', 'line\nbreak', 'back\slash'] }
[meta.types.'quote"key']
ordered = ['first', 'last']
[custom]
keep = 1979-05-27
`
			if err := os.WriteFile(path, []byte(existing), 0644); err != nil {
				t.Fatal(err)
			}
			before, err := LoadConfig(dir)
			if err != nil {
				t.Fatal(err)
			}
			var original map[string]any
			if err := toml.Unmarshal([]byte(existing), &original); err != nil {
				t.Fatal(err)
			}
			for round := 0; round < 2; round++ {
				result, err := InitMeta(dir, InitMetaOptions{Preset: true, NoComment: round == 1})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(result.TOML), 0644); err != nil {
					t.Fatal(err)
				}
				after, err := LoadConfig(dir)
				if err != nil {
					t.Fatalf("generated TOML: %v\n%s", err, result.TOML)
				}
				for key, want := range before.Meta.Types {
					if !reflect.DeepEqual(after.Meta.Types[key], want) {
						t.Errorf("type %q changed: %+v", key, after.Meta.Types[key])
					}
				}
				if !reflect.DeepEqual(before.Build, after.Build) || !reflect.DeepEqual(before.Exclude, after.Exclude) || !reflect.DeepEqual(before.Query, after.Query) || !reflect.DeepEqual(before.Meta.Profiles, after.Meta.Profiles) || !reflect.DeepEqual(before.Meta.LinkKeys, after.Meta.LinkKeys) {
					t.Fatalf("settings changed: before=%+v after=%+v", before, after)
				}
				var generated map[string]any
				if err := toml.Unmarshal([]byte(result.TOML), &generated); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(original["custom"], generated["custom"]) {
					t.Fatal("unknown settings changed")
				}
			}
		})
	}
}
