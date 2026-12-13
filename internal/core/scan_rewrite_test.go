package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

func TestConvertSucceedsWhenIndexPlacementCannotBeInspected(t *testing.T) {
	vault := t.TempDir()
	const source = "[Target](Target.md)\n"
	writeStatusFile(t, vault, "Note.md", source)
	writeStatusFile(t, vault, "Target.md", "# Target\n")
	outside := t.TempDir()
	writeStatusFile(t, outside, "file.txt", "not a directory\n")
	private := t.TempDir()
	if err := os.Chmod(private, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(private, 0700); err != nil {
			t.Error(err)
		}
	})
	dbPath := filepath.Join(private, "Build.sqlite")
	if _, err := os.Lstat(dbPath); !errors.Is(err, os.ErrPermission) {
		t.Skipf("test requires an unsearchable directory: %v", err)
	}
	t.Setenv("XDG_CACHE_HOME", private)
	locations := []Locations{
		{},
		{DBPath: dbPath},
		{DBPath: filepath.Join(private, "nested", "Build.sqlite")},
		{DBPath: filepath.Join(outside, "missing", "Build.sqlite")},
		{DBPath: filepath.Join(outside, "file.txt", "Build.sqlite")},
	}
	for _, location := range locations {
		result, err := Convert(vault, ConvertOptions{ToFormat: "wikilink", DryRun: true}, location)
		if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].File != "Note.md" {
			t.Fatalf("convert using %+v = %+v, %v", location, result, err)
		}
	}
	if got := mustReadFile(t, filepath.Join(vault, "Note.md")); string(got) != source {
		t.Fatalf("dry run changed note: %q", got)
	}
	entries, err := os.ReadDir(vault)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"Note.md", "Target.md"}) {
		t.Fatalf("vault entries = %v", names)
	}
}

func TestSimplifyFallsBackWhenIndexPathHasNoDirectory(t *testing.T) {
	vault, outside := t.TempDir(), t.TempDir()
	writeStatusFile(t, vault, "A.md", "[[sub/B]]\n")
	writeStatusFile(t, vault, "sub/B.md", "# B\n")
	writeStatusFile(t, outside, "file", "not a directory\n")
	location := Locations{DBPath: filepath.Join(outside, "file", "index.sqlite")}
	if _, err := Simplify(vault, SimplifyOptions{}, location); err != nil {
		t.Fatal(err)
	}
	assertMigrationFile(t, filepath.Join(vault, "A.md"), "[[B]]\n")
}

func TestScanSkipsIndexLookupWhenAllMarkdownIsExcluded(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	vault := t.TempDir()
	const source = "[ignore](Ignored.md)\n"
	writeStatusFile(t, vault, "Ignored.md", source)
	writeStatusFile(t, vault, "mdhop.toml", "[build]\nexclude_paths = [\"Ignored.md\"]\n")
	result, err := Convert(vault, ConvertOptions{ToFormat: "wikilink", DryRun: true})
	if err != nil || len(result.Rewritten) != 0 {
		t.Fatalf("convert = %+v, %v, want no rewrites", result, err)
	}
	if got := mustReadFile(t, filepath.Join(vault, "Ignored.md")); string(got) != source {
		t.Fatalf("excluded note changed: %q", got)
	}
	if entries, err := os.ReadDir(vault); err != nil || len(entries) != 2 {
		t.Fatalf("vault entries = %v, %v, want note and config only", entries, err)
	}
}

func TestScanExcludesSelectedMarkdownIndex(t *testing.T) {
	for _, operation := range []string{"convert", "repair", "simplify", "disambiguate"} {
		t.Run(operation, func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(vault, "generated", "index.md")}
			if err := os.MkdirAll(filepath.Join(vault, "notes"), 0700); err != nil {
				t.Fatal(err)
			}
			source, want := "[[index]]\n", "[[notes/index]]\n"
			switch operation {
			case "convert":
				source, want = "[index](notes/index.md)\n", "[[./notes/index]]\n"
			case "repair":
				source, want = "[[missing/index]]\n", "[[index]]\n"
			case "simplify":
				source, want = "[[notes/index]]\n", "[[index]]\n"
			}
			for name, content := range map[string]string{"A.md": source, "notes/index.md": "# Index\n"} {
				if err := os.WriteFile(filepath.Join(vault, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			// Store links on separate lines so treating SQLite bytes as Markdown would
			// produce rewrites, including a conversion that would corrupt the index.
			payload := "\n[index](notes/index.md)\n[[missing/index]]\n[[notes/index]]\n[[index]]\n"
			db, err := openSQLiteFixture(indexfs.FromLocation(disk.Path(location.DBPath)))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO meta(node_id, key, value, line) SELECT id, 'scan_payload', ?, 1 FROM nodes WHERE path = 'A.md'", payload); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(location.DBPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(before, []byte(payload)) {
				t.Fatal("fixture does not contain rewriteable links")
			}
			var rewritten []RewrittenLink
			switch operation {
			case "convert":
				result, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}, location)
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
				_, err = Convert(vault, ConvertOptions{ToFormat: "wikilink", Files: []string{"generated/index.md"}}, location)
				if err == nil || !strings.Contains(err.Error(), "file not found or excluded") {
					t.Fatalf("index file error: %v", err)
				}
			case "repair":
				result, err := Repair(vault, RepairOptions{}, location)
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
			case "simplify":
				result, err := Simplify(vault, SimplifyOptions{}, location)
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
				if len(result.Skipped) != 0 {
					t.Fatalf("unexpected ambiguity: %+v", result.Skipped)
				}
				_, err = Simplify(vault, SimplifyOptions{Files: []string{"generated/index.md"}}, location)
				if !errors.Is(err, ErrFileNotFound) {
					t.Fatalf("index file error: %v", err)
				}
			case "disambiguate":
				result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "index"}, location)
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
				_, err = DisambiguateScan(vault, DisambiguateOptions{Name: "index", Files: []string{"generated/index.md"}}, location)
				if !errors.Is(err, ErrFileNotFound) {
					t.Fatalf("index file error: %v", err)
				}
			}
			if len(rewritten) != 1 || rewritten[0].File != "A.md" {
				t.Fatalf("rewritten=%+v", rewritten)
			}
			content, err := os.ReadFile(filepath.Join(vault, "A.md"))
			if err != nil || string(content) != want {
				t.Fatalf("source=%q err=%v, want %q", content, err, want)
			}
			after, err := os.ReadFile(location.DBPath)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("scan changed index bytes: %v", err)
			}
		})
	}
}

func TestScanExcludesAlternateMarkdownIndexSpellings(t *testing.T) {
	const payload = "\n[T](notes/Target.md)\n[[missing/Target]]\n[[notes/Target]]\n[[Target]]\n"
	const leakedFrontmatter = "---\nleaked: 1\n---\n" + payload
	for _, spelling := range indexSpellings() {
		selected := strings.TrimSuffix(spelling.selected, ".sqlite") + ".md"
		alternateName := strings.TrimSuffix(spelling.alternate, ".sqlite") + ".md"
		t.Run(spelling.description, func(t *testing.T) {
			for _, operation := range []string{"convert", "repair", "simplify", "disambiguate", "init-meta"} {
				t.Run(operation, func(t *testing.T) {
					vault := t.TempDir()
					original := filepath.Join(vault, selected)
					alternate := Locations{DBPath: filepath.Join(vault, alternateName)}
					source, want := "[[Target]]\n", "[[notes/Target]]\n"
					switch operation {
					case "convert":
						source, want = "[T](notes/Target.md)\n", "[[./notes/Target|T]]\n"
					case "repair":
						source, want = "[[missing/Target]]\n", "[[Target]]\n"
					case "simplify":
						source, want = "[[notes/Target]]\n", "[[Target]]\n"
					case "init-meta":
						source, want = "---\nkind: note\n---\n", "---\nkind: note\n---\n"
					}
					writeStatusFile(t, vault, "A.md", source)
					writeStatusFile(t, vault, "notes/Target.md", "# Target\n")
					if _, err := Build(vault, Locations{DBPath: original}); err != nil {
						t.Fatal(err)
					}
					requireSameIndexEntry(t, original, alternate.DBPath)
					db, err := openSQLiteFixture(indexfs.FromLocation(disk.Path(original)))
					if err != nil {
						t.Fatal(err)
					}
					if _, err := db.Exec("INSERT INTO meta(node_id, key, value, line) SELECT id, 'scan_payload', ?, 1 FROM nodes WHERE path = 'A.md'", payload); err != nil {
						t.Fatal(err)
					}
					if err := db.Close(); err != nil {
						t.Fatal(err)
					}
					leftovers := []string{
						selected + ".tmp-selected.md",
						selected + mutationRecordSuffix + ".tmp-selected.md",
						alternateName + ".tmp-alternate.md",
						alternateName + mutationRecordSuffix + ".tmp-alternate.md",
					}
					for _, name := range leftovers {
						writeStatusFile(t, vault, name, leakedFrontmatter)
					}
					before := mustReadFile(t, original)

					var rewritten []RewrittenLink
					switch operation {
					case "convert":
						result, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}, alternate)
						if err != nil {
							t.Fatal(err)
						}
						rewritten = result.Rewritten
					case "repair":
						result, err := Repair(vault, RepairOptions{}, alternate)
						if err != nil {
							t.Fatal(err)
						}
						rewritten = result.Rewritten
					case "simplify":
						result, err := Simplify(vault, SimplifyOptions{}, alternate)
						if err != nil {
							t.Fatal(err)
						}
						rewritten = result.Rewritten
					case "disambiguate":
						result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "Target"}, alternate)
						if err != nil {
							t.Fatal(err)
						}
						rewritten = result.Rewritten
					case "init-meta":
						files, err := collectIndexFreeMarkdown(vault, []Locations{alternate})
						if err != nil || !slices.Equal(files, testLogicalPaths("A.md", "notes/Target.md")) {
							t.Fatalf("scanned files = %v, %v", files, err)
						}
						inferred, err := scanMetaTypes(vault, Config{}, alternate)
						if err != nil {
							t.Fatal(err)
						}
						if _, ok := inferred["leaked"]; ok || len(inferred) != 1 {
							t.Fatalf("inferred = %+v, want only kind", inferred)
						}
					}
					if operation != "init-meta" && (len(rewritten) != 1 || rewritten[0].File != "A.md") {
						t.Fatalf("rewritten=%+v", rewritten)
					}
					if got := mustReadFile(t, filepath.Join(vault, "A.md")); string(got) != want {
						t.Fatalf("source=%q, want %q", got, want)
					}
					if after := mustReadFile(t, original); !bytes.Equal(before, after) {
						t.Fatal("scan changed index bytes")
					}
					for _, name := range leftovers {
						if got := mustReadFile(t, filepath.Join(vault, name)); string(got) != leakedFrontmatter {
							t.Fatalf("scan changed %s: %q", name, got)
						}
					}
				})
			}
		})
	}
}
