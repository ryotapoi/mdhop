package core

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

	inferred, err := scanMetaTypes(vault, Config{}, Locations{})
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
	t.Run("threshold 80 percent date", func(t *testing.T) {
		stats := &keyStats{total: 10, dateMatch: 8, samples: []string{"2024-01-01"}}
		got := inferType(stats)
		if got.InferredType != MetaTypeDate {
			t.Errorf("got %q, want date", got.InferredType)
		}
		if got.TotalValues != 10 || got.MatchCount != 8 {
			t.Errorf("counts: total=%d match=%d", got.TotalValues, got.MatchCount)
		}
	})

	t.Run("below threshold falls to string", func(t *testing.T) {
		stats := &keyStats{total: 10, dateMatch: 7, samples: []string{"2024-01-01"}}
		got := inferType(stats)
		if got.InferredType != MetaTypeString {
			t.Errorf("got %q, want string", got.InferredType)
		}
	})

	t.Run("mixed types uses best match", func(t *testing.T) {
		stats := &keyStats{total: 10, dateMatch: 2, numberMatch: 9, samples: []string{"42"}}
		got := inferType(stats)
		if got.InferredType != MetaTypeNumber {
			t.Errorf("got %q, want number", got.InferredType)
		}
	})

	t.Run("empty values excluded from denominator", func(t *testing.T) {
		stats := &keyStats{total: 0}
		got := inferType(stats)
		if got.InferredType != MetaTypeString {
			t.Errorf("got %q, want string", got.InferredType)
		}
	})

	t.Run("low cardinality noted", func(t *testing.T) {
		unique := map[string]struct{}{
			"draft": {}, "review": {}, "done": {},
		}
		stats := &keyStats{
			total: 10, uniqueValues: boundedUniqueValues{byValue: unique},
			samples: []string{"draft", "review", "done"},
		}
		got := inferType(stats)
		if got.InferredType != MetaTypeString {
			t.Errorf("got %q, want string", got.InferredType)
		}
		if want := []string{"done", "draft", "review"}; !slices.Equal(got.UniqueValues, want) {
			t.Errorf("unique values = %v, want %v", got.UniqueValues, want)
		}
	})

	t.Run("high cardinality unique values nil", func(t *testing.T) {
		stats := &keyStats{
			total: 25, uniqueValues: boundedUniqueValues{exceeded: true},
			samples: []string{"a"},
		}
		got := inferType(stats)
		if got.UniqueValues != nil {
			t.Errorf("expected nil unique values for high cardinality")
		}
	})

}

func TestScanMetaTypes(t *testing.T) {
	vault := copyVault(t, "vault_init_meta")

	cfg, err := LoadConfig(vault)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	inferred, err := scanMetaTypes(vault, cfg, Locations{})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	if _, ok := inferred["tags"]; ok {
		t.Error("tags should be skipped")
	}
	if _, ok := inferred["aliases"]; ok {
		t.Error("aliases should be skipped")
	}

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

	if im, ok := inferred["priority"]; !ok {
		t.Error("missing priority")
	} else if im.InferredType != MetaTypeNumber {
		t.Errorf("priority type: %q, want number", im.InferredType)
	}

	if im, ok := inferred["version"]; !ok {
		t.Error("missing version")
	} else if im.InferredType != MetaTypeSemver {
		t.Errorf("version type: %q, want semver", im.InferredType)
	}

	if im, ok := inferred["status"]; !ok {
		t.Error("missing status")
	} else {
		if im.InferredType != MetaTypeString {
			t.Errorf("status type: %q, want string", im.InferredType)
		}
		if len(im.UniqueValues) == 0 {
			t.Error("status should have unique values listed")
		}
	}

	if _, ok := inferred["title"]; !ok {
		t.Error("missing title")
	}
}

func TestGenerateMetaTOML(t *testing.T) {
	t.Run("ordered candidate comment", func(t *testing.T) {
		types := map[string]MetaTypeInfo{
			"status": {Name: MetaTypeString},
		}
		inferred := map[string]InferredMeta{
			"status": {
				InferredType: MetaTypeString,
				TotalValues:  10, MatchCount: 0,
				SampleValues: []string{"draft", "review", "done"},
				UniqueValues: []string{"done", "draft", "review"},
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
				InferredType: MetaTypeDate,
				TotalValues:  15, MatchCount: 15,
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
			"priority": {InferredType: MetaTypeNumber, TotalValues: 6, MatchCount: 6},
			"old":      {InferredType: MetaTypeNumber, TotalValues: 5, MatchCount: 5},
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

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(out), 0644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(dir)
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if !reflect.DeepEqual(types, cfg.Meta.Types) {
			t.Errorf("types changed: got %+v, want %+v", cfg.Meta.Types, types)
		}
	})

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
		if !strings.Contains(result.TOML, "created = 'string'") {
			t.Errorf("created should be string (below threshold) in:\n%s", result.TOML)
		}
	})

	t.Run("combined preset and scan", func(t *testing.T) {
		vault := copyVault(t, "vault_init_meta")
		result, err := InitMeta(vault, InitMetaOptions{Preset: true, Scan: true})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.TOML, "priority = 'number'") {
			t.Errorf("missing scanned key in:\n%s", result.TOML)
		}
		if !strings.Contains(result.TOML, "deadline = 'date'") {
			t.Errorf("missing preset-only key in:\n%s", result.TOML)
		}
	})

	t.Run("merge with existing config", func(t *testing.T) {
		vault := copyVault(t, "vault_init_meta")
		existing := "[build]\nexclude_paths = ['templates/*']\n\n[meta]\n[meta.types]\npriority = 'string'\n"
		if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte(existing), 0644); err != nil {
			t.Fatal(err)
		}
		result, err := InitMeta(vault, InitMetaOptions{Preset: true})
		if err != nil {
			t.Fatal(err)
		}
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
		if !strings.Contains(result.TOML, "priority = 'string'") || strings.Contains(result.TOML, "priority = 'number'") {
			t.Errorf("existing priority type not preserved:\n%s", result.TOML)
		}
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

func TestWriteInitMetaConfigProtectsChangedDestination(t *testing.T) {
	const original = "# before!\n[meta.types]\nrank = 'string'\n"
	const edited = "# changed\n[meta.types]\nrank = 'string'\n"
	for _, scenario := range []string{"raw edit", "replacement", "symlink", "dangling symlink", "permissions"} {
		t.Run(scenario, func(t *testing.T) {
			vault := t.TempDir()
			dir := t.TempDir()
			path := filepath.Join(dir, "selected.toml")
			target := filepath.Join(dir, "target.toml")
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			initial, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			locations := Locations{ConfigPath: path, DBPath: filepath.Join(dir, "never.sqlite")}
			configured, err := LoadVaultConfig(vault, locations)
			if err != nil {
				t.Fatal(err)
			}
			options := InitMetaWriteOptions{ConfigInfo: initial}
			verify := func() error {
				temps, err := filepath.Glob(path + ".tmp-*")
				if err != nil || len(temps) != 1 || readTestFile(t, temps[0]) != "generated" {
					t.Fatalf("generated temporary file not found: %v, %v", temps, err)
				}
				switch scenario {
				case "raw edit":
					err = os.WriteFile(path, []byte(edited), 0600)
				case "replacement":
					if err := os.WriteFile(target, []byte(original), 0600); err != nil {
						t.Fatal(err)
					}
					err = os.Rename(target, path)
				case "symlink", "dangling symlink":
					if scenario == "symlink" {
						if err := os.WriteFile(target, []byte(original), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					err = os.Symlink(target, path)
				case "permissions":
					err = os.Chmod(path, 0644)
				}
				if err != nil {
					t.Fatal(err)
				}
				return configured.VerifyInitMetaConfig(options)
			}
			err = WriteInitMetaConfig(configured, initial, "generated", verify)
			if err == nil || !strings.Contains(err.Error(), "changed during init-meta") || !strings.Contains(err.Error(), path) {
				t.Fatalf("expected selected configuration conflict, got %v", err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "symlink", "dangling symlink":
				if got, err := os.Readlink(path); err != nil || got != target {
					t.Fatalf("selected link = %q, %v; want %q", got, err, target)
				}
				if scenario == "symlink" && readTestFile(t, target) != original {
					t.Fatal("link target contents changed")
				}
				if scenario == "dangling symlink" {
					if _, err := os.Lstat(target); !os.IsNotExist(err) {
						t.Fatalf("dangling link target was created: %v", err)
					}
				}
			default:
				want := original
				if scenario == "raw edit" {
					want = edited
				}
				if got := readTestFile(t, path); got != want {
					t.Errorf("configuration = %q, want %q", got, want)
				}
				if scenario == "replacement" && os.SameFile(initial, info) {
					t.Error("replacement was discarded")
				}
				if scenario == "permissions" && info.Mode().Perm() != 0644 {
					t.Errorf("permissions = %o, want 644", info.Mode().Perm())
				}
			}
			if temps, err := filepath.Glob(path + ".tmp-*"); err != nil || len(temps) != 0 {
				t.Fatalf("owned temp files remain: %v, %v", temps, err)
			}
			if matches, err := filepath.Glob(locations.DBPath + "*"); err != nil || len(matches) != 0 {
				t.Fatalf("index files exist: %v, %v", matches, err)
			}
		})
	}
}
