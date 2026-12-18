package core

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/testutil"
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
			payload := "\n[index](notes/index.md)\n[[missing/index]]\n[[notes/index]]\n[[index]]\n"
			db, err := openSQLiteFixture(indexfs.FromLocation(disk.FromOS(location.DBPath)))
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
					db, err := openSQLiteFixture(indexfs.FromLocation(disk.FromOS(original)))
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

func TestScanRewriteExcludesNewDefaultLockFromAssets(t *testing.T) {
	vault := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(vault, "visible-cache"))
	const source = "[[index.sqlite.lock]]\n"
	const converted = "[index.sqlite.lock](/index.sqlite.lock)\n"
	writeStatusFile(t, vault, "Note.md", source)
	opts := ConvertOptions{ToFormat: "markdown"}
	result, err := Convert(vault, opts)
	if err != nil || len(result.Rewritten) != 1 {
		t.Fatalf("convert=%+v err=%v", result, err)
	}
	assertMigrationFile(t, filepath.Join(vault, "Note.md"), converted)
	writeStatusFile(t, vault, "Note.md", source)
	opts.DryRun = true
	preview, err := Convert(vault, opts)
	if err != nil || !slices.Equal(result.Rewritten, preview.Rewritten) {
		t.Fatalf("preview=%+v err=%v, want %+v", preview, err, result)
	}
}

func TestScanRewriteDoesNotCreateMissingVault(t *testing.T) {
	vault := filepath.Join(t.TempDir(), "missing")
	location := Locations{DBPath: filepath.Join(vault, "index.sqlite")}

	_, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}, location)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("convert error = %v, want missing vault", err)
	}
	if _, err := os.Stat(vault); !os.IsNotExist(err) {
		t.Fatalf("vault path stat error = %v, want missing vault", err)
	}
}

func TestScanRewriteReadsCurrentConfig(t *testing.T) {
	vault := t.TempDir()
	const source = "[[Target]]\n"
	writeStatusFile(t, vault, "Note.md", source)
	configured, err := LoadVaultConfig(vault, Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	writeStatusFile(t, vault, "mdhop.toml", "[build]\nexclude_paths = ['Note.md']\n")
	result, err := configured.Convert(ConvertOptions{ToFormat: "markdown"})
	if err != nil || len(result.Rewritten) != 0 {
		t.Fatalf("convert=%+v err=%v, want no rewrites", result, err)
	}
	assertMigrationFile(t, filepath.Join(vault, "Note.md"), source)
}

func TestScanRewriteExcludesConcurrentMove(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	writeStatusFile(t, vault, "old/Target.md", "# Target\n")
	writeStatusFile(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}

	const source = "[[Target]]\n"
	writeStatusFile(t, vault, "sources/Note.md", source)
	before := mustReadFile(t, location.DBPath)
	opts := ConvertOptions{ToFormat: "markdown"}
	move := func() error {
		_, err := runMutationMove(t, vault, MoveOptions{From: "old/Target.md", To: "new/Target.md"}, location)
		return err
	}

	readDir := disk.ReadDir
	t.Cleanup(func() { disk.ReadDir = readDir })
	attempted := false
	var moveErr error
	disk.ReadDir = func(path disk.Path) ([]os.DirEntry, error) {
		if !attempted && disk.Base(path) == "sources" {
			attempted = true
			moveErr = move()
		}
		return readDir(path)
	}

	result, scanErr := Convert(vault, opts, location)
	converted := string(mustReadFile(t, filepath.Join(vault, "sources/Note.md")))
	_, oldErr := os.Stat(filepath.Join(vault, "old/Target.md"))
	_, newErr := os.Stat(filepath.Join(vault, "new/Target.md"))
	t.Logf("scan=%+v err=%v, move=%v, body=%q, old path=%v, new path=%v", result, scanErr, moveErr, converted, oldErr, newErr)
	if !attempted || !errors.Is(moveErr, ErrIndexLocked) {
		t.Fatalf("move attempted=%v err=%v, want ErrIndexLocked", attempted, moveErr)
	}
	if scanErr != nil || len(result.Rewritten) != 1 || converted != "[Target](/old/Target.md)\n" || oldErr != nil || !os.IsNotExist(newErr) {
		t.Fatalf("scan and move did not preserve the live link")
	}
	if after := mustReadFile(t, location.DBPath); !bytes.Equal(before, after) {
		t.Fatal("scan or rejected move modified index")
	}
	if entries, err := os.ReadDir(filepath.Dir(location.DBPath)); err != nil || len(entries) != 2 {
		t.Fatalf("index directory contains %v, %v, want index and lock only", entries, err)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	if err := move(); err != nil {
		t.Fatal(err)
	}
	assertMigrationFile(t, filepath.Join(vault, "sources/Note.md"), "[Target](/new/Target.md)\n")
}

func TestScanRewriteResumesAfterInterruption(t *testing.T) {
	const childVault = "MDHOP_TEST_INTERRUPTED_SCAN_VAULT"
	const interrupted = 19
	const source = "[[Target]]\n"
	const converted = "[Target](/Target.md)\n"
	opts := ConvertOptions{ToFormat: "markdown"}
	location := func(vault string) Locations {
		return Locations{DBPath: filepath.Join(vault, "index.sqlite")}
	}
	if vault := os.Getenv(childVault); vault != "" {
		write := mutation.TestHooks.Write
		mutation.TestHooks.Write = func(path disk.Path, content []byte, mode os.FileMode) error {
			if disk.Base(path) == "B.md" {
				os.Exit(interrupted)
			}
			return write(path, content, mode)
		}
		_, err := Convert(vault, opts, location(vault))
		t.Fatalf("scan did not reach the interruption point: %v", err)
	}
	fixture := func() string {
		vault := t.TempDir()
		writeStatusFile(t, vault, "A.md", source)
		writeStatusFile(t, vault, "B.md", source)
		writeStatusFile(t, vault, "Target.md", "# Target\n")
		return vault
	}
	vault, uninterrupted := fixture(), fixture()
	if _, err := Convert(uninterrupted, opts, location(uninterrupted)); err != nil {
		t.Fatal(err)
	}
	cmd := testutil.ChildCommand(t.Context(), "-test.run=^TestScanRewriteResumesAfterInterruption$")
	cmd.Env = append(os.Environ(), childVault+"="+vault)
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != interrupted {
		t.Fatalf("subprocess = %v, %s", err, output)
	}

	a, b := filepath.Join(vault, "A.md"), filepath.Join(vault, "B.md")
	t.Logf("after exit %d: A=%q B=%q", interrupted, mustReadFile(t, a), mustReadFile(t, b))
	assertMigrationFile(t, a, converted)
	assertMigrationFile(t, b, source)
	if _, err := os.Stat(location(vault).DBPath + mutationRecordSuffix); !os.IsNotExist(err) {
		t.Fatalf("unexpected interruption record: %v", err)
	}
	for _, wantRewrites := range []int{1, 0} {
		result, err := Convert(vault, opts, location(vault))
		if err != nil || len(result.Rewritten) != wantRewrites {
			t.Fatalf("rerun=%+v err=%v, want %d rewrites", result, err, wantRewrites)
		}
		for _, path := range []string{"A.md", "B.md"} {
			body := mustReadFile(t, filepath.Join(vault, path))
			t.Logf("after rerun (%d rewrites): %s=%q", wantRewrites, path, body)
			if !bytes.Equal(body, mustReadFile(t, filepath.Join(uninterrupted, path))) {
				t.Fatalf("%s did not converge to the uninterrupted result", path)
			}
		}
	}
}
