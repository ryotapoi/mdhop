package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestConvertLegacyConfig(t *testing.T) {
	data := []byte(`build:
  exclude_paths: ['private/**']
exclude:
  paths: ['archive/**']
  tags: [hidden]
query:
  hide:
    paths: ['secret/**']
    tags: [private]
  via:
    include:
      paths: ['public/**']
      tags: [topic]
    exclude: {}
meta:
  types:
    title: string
    score: number
    created: date
    version: semver
    priority: {ordered: [low, high]}
  profiles:
    - path: 'public/**'
      require: [title, score]
  link_keys: [parent]
`)
	converted, err := convertLegacyConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := decodeConfig(converted, "test")
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Build:   BuildConfig{ExcludePaths: []string{"private/**"}},
		Exclude: ExcludeConfig{Paths: []string{"archive/**"}, Tags: []string{"hidden"}},
		Query:   QueryConfig{Hide: ExcludeConfig{Paths: []string{"secret/**"}, Tags: []string{"private"}}, Via: QueryViaConfig{Include: ExcludeConfig{Paths: []string{"public/**"}, Tags: []string{"topic"}}, Exclude: &ExcludeConfig{}}},
		Meta:    MetaConfig{Types: map[string]MetaTypeInfo{"title": {Name: MetaTypeString}, "score": {Name: MetaTypeNumber}, "created": {Name: MetaTypeDate}, "version": {Name: MetaTypeSemver}, "priority": {Name: MetaTypeOrdered, OrderedValues: []string{"low", "high"}}}, Profiles: []MetaRequireProfile{{Path: "public/**", Require: []string{"title", "score"}}}, LinkKeys: []string{"parent"}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("got %#v, want %#v; TOML:\n%s", cfg, want, converted)
	}
	for _, input := range []string{"", "# empty\n", "{}", "null", "exclude: {tags: null}", "query: {via: {include: {}}}", "exclude: {tags: &tags [private]}\nquery: {hide: {tags: *tags}}"} {
		converted, err := convertLegacyConfig([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := decodeConfig(converted, "test")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Query.Via.Exclude != nil {
			t.Fatal("absent via.exclude became explicit")
		}
	}
}

func TestConvertLegacyConfigScalarStrings(t *testing.T) {
	converted, err := convertLegacyConfig([]byte("exclude: {tags: [2025, true, null]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := decodeConfig(converted, "test")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Exclude.Tags, []string{"2025", "true", ""}) {
		t.Fatalf("tags: %v", cfg.Exclude.Tags)
	}
}

func TestConvertLegacyConfigRejectsLoss(t *testing.T) {
	for _, input := range []string{
		"unknown: 1", "build: {unknown: []}", "query: {via: {unknown: {}}}",
		"query: {via: {exclude: null}}", "meta: {types: {x: {ordered: [low], extra: []}}}",
		"meta: {types: {x: boolean}}", "meta: {types: {x: {ordered: [low, low]}}}",
		"meta: {link_keys: [tags]}", "meta: {profiles: [{require: []}]}",
		"build: {exclude_paths: '['}",
		"exclude: {paths: ['[a]']}",
		"query: {hide: {paths: ['[a]']}}",
		"query: {via: {include: {paths: ['[a]']}}}",
		"query: {via: {exclude: {paths: ['[a]']}}}",
		"exclude: {paths: ['[a]']}\nquery: {via: {exclude: {}}}",
		"---\n{}\n---\n{}", "meta: {types: {x: 3}}",
		"query: {hide: {<<: {tags: [a]}}}", "exclude: {}\nexclude: {}", "x: &x {x: *x}",
	} {
		t.Run(input, func(t *testing.T) {
			if data, err := convertLegacyConfig([]byte(input)); err == nil {
				t.Fatalf("accepted %q: %s", input, data)
			}
		})
	}
}

func migrationVault(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	vault := t.TempDir()
	mustMigrationWrite(t, filepath.Join(vault, "A.md"), "[[mdhop.yaml]] [[mdhop.toml]]\n")
	if err := os.Mkdir(filepath.Join(vault, ".mdhop"), 0700); err != nil {
		t.Fatal(err)
	}
	mustMigrationWrite(t, filepath.Join(vault, ".mdhop", "index.sqlite"), "old index")
	return vault
}
func mustMigrationWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func assertMigrationFile(t *testing.T, path, content string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != content {
		t.Fatalf("%s = %q, %v", path, data, err)
	}
}

func TestMigrateFinalIndex(t *testing.T) {
	for _, mode := range []string{"yaml", "toml", "none"} {
		t.Run(mode, func(t *testing.T) {
			vault := migrationVault(t)
			if mode == "yaml" {
				legacy := filepath.Join(vault, "mdhop.yaml")
				mustMigrationWrite(t, legacy, "query: {via: {exclude: {}}}\n")
				if err := os.Chmod(legacy, 0640); err != nil {
					t.Fatal(err)
				}
			}
			original := "# preserved formatting\n[query.via.exclude]\n"
			if mode == "toml" {
				mustMigrationWrite(t, filepath.Join(vault, "mdhop.toml"), original)
			}
			if _, err := Migrate(vault); err != nil {
				t.Fatal(err)
			}
			origin, err := readCacheOrigin(disk.FromOS(filepath.Dir(dbPath(vault))))
			canonical, canonicalErr := canonicalVault(vault)
			if err != nil || canonicalErr != nil || origin == nil || *origin != canonical.String() {
				t.Fatalf("migration origin=%v error=%v canonical error=%v", origin, err, canonicalErr)
			}
			for _, name := range []string{"mdhop.yaml", ".mdhop"} {
				if _, err := os.Lstat(filepath.Join(vault, name)); !os.IsNotExist(err) {
					t.Fatalf("%s remains: %v", name, err)
				}
			}
			if mode == "yaml" {
				info, err := os.Stat(filepath.Join(vault, "mdhop.toml"))
				if err != nil {
					t.Fatal(err)
				}
				if got := info.Mode().Perm(); got != 0640 {
					t.Fatalf("permissions = %o, want 640", got)
				}
				cfg, err := LoadConfig(vault)
				if err != nil || cfg.Query.Via.Exclude == nil {
					t.Fatalf("migrated configuration: %+v, %v", cfg, err)
				}
			}
			if mode == "toml" {
				assertMigrationFile(t, filepath.Join(vault, "mdhop.toml"), original)
			}
			if mode == "none" {
				if _, err := os.Stat(filepath.Join(vault, "mdhop.toml")); !os.IsNotExist(err) {
					t.Fatal("created unwanted config")
				}
			}
			status, err := Status(vault)
			if err != nil {
				t.Fatal(err)
			}
			if len(status.Deleted)+len(status.Untracked)+len(status.Modified) != 0 {
				t.Fatalf("status: %+v", status)
			}
			snapshot := func() []string {
				dbp, err := resolveDBPath(vault)
				if err != nil {
					t.Fatal(err)
				}
				db := openTestDB(t, dbp.String())
				defer db.Close()
				rows, err := db.Query("SELECT type || ':' || name || ':' || COALESCE(path, '') FROM nodes ORDER BY type,name,path")
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var got []string
				for rows.Next() {
					var value string
					if err := rows.Scan(&value); err != nil {
						t.Fatal(err)
					}
					got = append(got, value)
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				return got
			}
			resolved, err := Resolve(vault, "A.md", "[[mdhop.yaml]]")
			if err != nil {
				t.Fatal(err)
			}
			if resolved.Type != linkmodel.NodeTypePhantom {
				t.Fatalf("removed YAML resolution: %+v", resolved)
			}
			before := snapshot()
			if !strings.Contains(strings.Join(before, "\n"), "phantom:mdhop.yaml:") {
				t.Fatalf("deleted YAML is not phantom: %v", before)
			}
			if mode != "none" && !strings.Contains(strings.Join(before, "\n"), "asset:mdhop.toml:mdhop.toml") {
				t.Fatalf("missing TOML asset: %v", before)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			if after := snapshot(); !reflect.DeepEqual(before, after) {
				t.Fatalf("migration %v != normal build %v", before, after)
			}
		})
	}
}

func TestMigrateNextBuildRereadsNotes(t *testing.T) {
	vault := migrationVault(t)
	note := filepath.Join(vault, "A.md")
	mustMigrationWrite(t, note, "#old\n")
	before, err := os.Stat(note)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := Query(vault, EntrySpec{Tag: "old"}, QueryOptions{}); err != nil {
		t.Fatalf("migrate did not index the original tag: %v", err)
	}

	mustMigrationWrite(t, note, "#new\n")
	if err := os.Chtimes(note, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(note)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the edit changed the note's size or modification time")
	}

	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := Query(vault, EntrySpec{Tag: "new"}, QueryOptions{}); err != nil {
		t.Fatalf("first build after migrate did not index the same-signature edit: %v", err)
	}
}

func TestMigrateFailuresRetainLegacy(t *testing.T) {
	for _, mode := range []string{"conflict", "invalid", "save", "build", "cache", "cache-alias", "cache-alias-with-db-symlink", "config-symlink"} {
		t.Run(mode, func(t *testing.T) {
			vault := migrationVault(t)
			yamlPath := filepath.Join(vault, "mdhop.yaml")
			original := "exclude: {tags: [hidden]}\n"
			if mode == "invalid" {
				original = "unsupported: true\n"
			}
			mustMigrationWrite(t, yamlPath, original)
			dbp, err := resolveDBPath(vault)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(dbp.String()), 0700); err != nil {
				t.Fatal(err)
			}
			mustMigrationWrite(t, dbp.String(), "existing cache")
			switch mode {
			case "conflict":
				mustMigrationWrite(t, filepath.Join(vault, "mdhop.toml"), "# existing")
			case "save":
				if err := os.Chmod(vault, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(vault, 0700)
				if os.Geteuid() == 0 {
					t.Skip("permission checks require non-root")
				}
			case "build":
				writeInterpretationFiles(t, vault, map[string]string{
					"A.md":            "[[Conflict]]\n",
					"one/Conflict.md": "One\n",
					"two/Conflict.md": "Two\n",
				})
			case "cache":
				t.Setenv("XDG_CACHE_HOME", filepath.Join(vault, ".mdhop"))
			case "cache-alias", "cache-alias-with-db-symlink":
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(filepath.Join(vault, ".mdhop"), alias); err != nil {
					t.Fatal(err)
				}
				t.Setenv("XDG_CACHE_HOME", alias)
				if mode == "cache-alias-with-db-symlink" {
					aliasDB, err := resolveDBPath(vault)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(filepath.Dir(aliasDB.String()), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(dbp.String(), aliasDB.String()); err != nil {
						t.Fatal(err)
					}
				}
			case "config-symlink":
				target := filepath.Join(t.TempDir(), "target")
				mustMigrationWrite(t, target, "untouched")
				if err := os.Symlink(target, filepath.Join(vault, "mdhop.toml")); err != nil {
					t.Fatal(err)
				}
				defer assertMigrationFile(t, target, "untouched")
			}
			if _, err := Migrate(vault); err == nil {
				t.Fatal("expected migration failure")
			} else if mode == "build" && !strings.Contains(err.Error(), "ambiguous link") {
				t.Fatalf("migration error = %v, want link validation failure", err)
			}
			if strings.HasPrefix(mode, "cache") {
				selected, err := resolveDBPath(vault)
				if err != nil {
					t.Fatal(err)
				}
				assertPathAbsent(t, selected.String()+indexLockSuffix)
			}
			assertMigrationFile(t, yamlPath, original)
			assertMigrationFile(t, filepath.Join(vault, ".mdhop", "index.sqlite"), "old index")
			assertMigrationFile(t, dbp.String(), "existing cache")
			if mode == "build" {
				if _, err := os.Lstat(filepath.Join(vault, "mdhop.toml")); !os.IsNotExist(err) {
					t.Fatal("generated TOML not rolled back")
				}
			}
			temps, err := filepath.Glob(dbp.String() + ".tmp-*")
			if err != nil || len(temps) != 0 {
				t.Fatalf("temporary DBs: %v %v", temps, err)
			}
		})
	}
}

func TestMigrateNearestInputFailureRetainsIndexes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		note  string
		cause error
	}{
		{"broken-symlink", "Broken.md", os.ErrNotExist},
		{"directory-symlink", "Directory.md", syscall.EISDIR},
		{"unreadable-note", "Unreadable.md", os.ErrPermission},
		{"unicode-collision", "Café.md", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			mustMigrationWrite(t, filepath.Join(vault, "A.md"), "A\n")
			legacyIndex := filepath.Join(vault, ".mdhop", "index.sqlite")
			nearest := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &nearest, nil, Locations{DBPath: legacyIndex}); err != nil {
				t.Fatal(err)
			}
			off := linkmodel.WikilinkOff
			if _, err := BuildWithMode(vault, false, &off, nil); err != nil {
				t.Fatal(err)
			}
			cacheIndex, err := resolveDBPath(vault)
			if err != nil {
				t.Fatal(err)
			}
			originalIndexes := map[string][]byte{
				legacyIndex:         mustReadFile(t, legacyIndex),
				cacheIndex.String(): mustReadFile(t, cacheIndex.String()),
			}
			const legacyConfig = "exclude: {tags: [hidden]}\n"
			yamlPath := filepath.Join(vault, "mdhop.yaml")
			mustMigrationWrite(t, yamlPath, legacyConfig)

			note := filepath.Join(vault, tc.note)
			switch tc.name {
			case "broken-symlink":
				if err := os.Symlink("Missing.md", note); err != nil {
					t.Fatal(err)
				}
			case "directory-symlink":
				if err := os.Symlink(t.TempDir(), note); err != nil {
					t.Fatal(err)
				}
			case "unreadable-note":
				mustMigrationWrite(t, note, "unreadable\n")
				denyBuildTestPath(t, note, false)
			case "unicode-collision":
				mustMigrationWrite(t, note, "NFC\n")
				mustMigrationWrite(t, filepath.Join(vault, "Cafe\u0301.md"), "NFD\n")
				requireBuildUnicodeCollision(t, vault, tc.note)
			}

			result, err := Migrate(vault)
			if result != nil || err == nil {
				t.Fatalf("migration = %v, %v; want input failure", result, err)
			}
			if tc.cause != nil {
				var pathErr *os.PathError
				if !errors.Is(err, tc.cause) || !errors.As(err, &pathErr) || filepath.Base(pathErr.Path) != tc.note {
					t.Fatalf("migration error = %v; want %v for %s", err, tc.cause, tc.note)
				}
			} else {
				var collision *normalizedDiskPathCollision
				if !errors.As(err, &collision) {
					t.Fatalf("migration error = %v; want Unicode path collision", err)
				}
			}
			assertMigrationFile(t, yamlPath, legacyConfig)
			for path, original := range originalIndexes {
				if !bytes.Equal(mustReadFile(t, path), original) {
					t.Errorf("index contents changed: %s", path)
				}
			}
			assertPathAbsent(t, filepath.Join(vault, "mdhop.toml"))
		})
	}
}

func TestMigrateInvalidTOMLGlobsRetainLegacy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
		cache  bool
	}{
		{"exclude", "[exclude]\npaths = ['[a]']\n", true},
		{"via-exclude", "[query.via.exclude]\npaths = ['[a]']\n", true},
		{"no-cache", "[exclude]\npaths = ['[a]']\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := migrationVault(t)
			config := filepath.Join(vault, "mdhop.toml")
			mustMigrationWrite(t, config, tc.config)
			dbp, err := resolveDBPath(vault)
			if err != nil {
				t.Fatal(err)
			}
			if tc.cache {
				if err := os.MkdirAll(filepath.Dir(dbp.String()), 0700); err != nil {
					t.Fatal(err)
				}
				mustMigrationWrite(t, dbp.String(), "existing cache")
			}
			if _, err := Migrate(vault); err == nil || !strings.Contains(err.Error(), "unsupported glob pattern") {
				t.Fatalf("expected glob validation failure, got %v", err)
			}
			assertMigrationFile(t, config, tc.config)
			assertMigrationFile(t, filepath.Join(vault, ".mdhop", "index.sqlite"), "old index")
			if tc.cache {
				assertMigrationFile(t, dbp.String(), "existing cache")
			} else if _, err := os.Lstat(dbp.String()); !os.IsNotExist(err) {
				t.Fatalf("cache index created: %v", err)
			}
			temps, err := filepath.Glob(dbp.String() + ".tmp-*")
			if err != nil || len(temps) != 0 {
				t.Fatalf("temporary DBs: %v %v", temps, err)
			}
		})
	}
}

func TestMigrateRejectsCacheInsideLegacySymlinkTarget(t *testing.T) {
	vault := migrationVault(t)
	legacy := filepath.Join(vault, ".mdhop")
	target := filepath.Join(t.TempDir(), "legacy-index")
	if err := os.Rename(legacy, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, legacy); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", target)
	selected, err := resolveDBPath(vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(vault); err == nil {
		t.Fatal("expected migration failure")
	}
	assertMigrationFile(t, filepath.Join(target, "index.sqlite"), "old index")
	assertPathAbsent(t, filepath.Dir(selected.String()))
}

func TestMigratePlacementWithAbsentLegacyIndex(t *testing.T) {
	for _, cacheDir := range []string{".mdhop", ".mdhop-cache"} {
		t.Run(cacheDir, func(t *testing.T) {
			vault := t.TempDir()
			legacyYAML := filepath.Join(vault, "mdhop.yaml")
			mustMigrationWrite(t, legacyYAML, "{}\n")
			cache := filepath.Join(vault, cacheDir)
			t.Setenv("XDG_CACHE_HOME", cache)
			_, err := Migrate(vault)
			if cacheDir == ".mdhop" {
				if err == nil || !strings.Contains(err.Error(), "default cache index conflicts with migration targets") {
					t.Fatalf("migration placement error = %v", err)
				}
				assertPathAbsent(t, cache)
				assertPathAbsent(t, filepath.Join(vault, "mdhop.toml"))
				assertMigrationFile(t, legacyYAML, "{}\n")
				return
			}
			if err != nil {
				t.Fatalf("migration rejected distinct cache directory: %v", err)
			}
			if _, err := Status(vault); err != nil {
				t.Fatalf("read newly migrated index: %v", err)
			}
			selected, err := resolveDBPath(vault)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(selected.String() + indexLockSuffix); err != nil {
				t.Fatalf("missing lock after migration: %v", err)
			}
		})
	}
}

func TestMigrateCleanupFailureReportsState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks require non-root")
	}
	vault := migrationVault(t)
	mustMigrationWrite(t, filepath.Join(vault, "mdhop.yaml"), "{}")
	oldDir := filepath.Join(vault, ".mdhop")
	if err := os.Chmod(oldDir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(oldDir, 0700)
	_, err := Migrate(vault)
	if err == nil || !strings.Contains(err.Error(), "index rebuilt") || !strings.Contains(err.Error(), oldDir) {
		t.Fatalf("cleanup error: %v", err)
	}
	assertMigrationFile(t, filepath.Join(oldDir, "index.sqlite"), "old index")
	if _, err := os.Stat(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Status(vault); err != nil {
		t.Fatal(err)
	}
}
