package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

// Require observed distinct entries, rather than assuming the OS's normalization policy.
func requireBuildUnicodeCollision(t *testing.T, parent, normalized string) {
	t.Helper()
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		t.Logf("disk entry: %+q bytes=% x", entry.Name(), []byte(entry.Name()))
		if vaultpath.Normalize(entry.Name()).String() == normalized {
			count++
		}
	}
	if count != 2 {
		if runtime.GOOS == "linux" {
			t.Fatalf("Linux requires two normalization candidates, got %d", count)
		}
		if count != 1 {
			t.Fatalf("unexpected normalization candidates: %d", count)
		}
		t.Skipf("filesystem aliases NFC/NFD: enumerated %d candidate for %s", count, normalized)
	}
}

func buildUnicodeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			result[rel] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		result[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestBuildUnicodeCollision(t *testing.T) {
	// Each publication route is exercised once; both file kinds and ancestor
	// collisions are covered without repeating every combination.
	cases := []struct{ name, mode, first, second, normalized string }{
		{"initial_note", "initial", "Café.md", "Cafe\u0301.md", "Café.md"},
		{"full_asset", "full", "Café.png", "Cafe\u0301.png", "Café.png"},
		{"incremental_ancestor", "incremental", "Café/A.md", "Cafe\u0301/B.md", "Café"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vault, index := t.TempDir(), t.TempDir()
			locations := Locations{DBPath: filepath.Join(index, "index.sqlite")}
			buildTestWrite(t, vault, "Keep.md", "keep\n")
			if tc.mode != "initial" {
				if _, err := buildStrict(vault, locations); err != nil {
					t.Fatal(err)
				}
			}
			buildTestWrite(t, vault, tc.first, "first\n")
			buildTestWrite(t, vault, tc.second, "second\n")
			requireBuildUnicodeCollision(t, vault, tc.normalized)
			beforeVault, beforeIndex := buildUnicodeSnapshot(t, vault), buildUnicodeSnapshot(t, index)
			var result *BuildResult
			var err error
			if tc.mode == "full" {
				result, err = BuildFull(vault, locations)
			} else if tc.mode == "initial" {
				result, err = buildStrict(vault, locations)
			} else {
				result, err = Build(vault, locations)
			}
			if err == nil || result != nil {
				t.Fatalf("collision build = %v, %v", result, err)
			}
			first, second := strings.Split(tc.first, "/")[0], strings.Split(tc.second, "/")[0]
			for _, want := range []string{"ambiguous normalized disk path: " + filepath.Join(vault, tc.normalized), fmt.Sprintf("%+q", filepath.Join(vault, first)), fmt.Sprintf("%+q", filepath.Join(vault, second))} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("diagnostic %q lacks %q", err, want)
				}
			}
			if !reflect.DeepEqual(beforeVault, buildUnicodeSnapshot(t, vault)) {
				t.Fatal("rejection modified vault inputs")
			}
			afterIndex := buildUnicodeSnapshot(t, index)
			lockName := filepath.Base(locations.DBPath) + indexLockSuffix
			if _, existed := beforeIndex[lockName]; !existed && afterIndex[lockName] == "" {
				delete(afterIndex, lockName)
			}
			if !reflect.DeepEqual(beforeIndex, afterIndex) {
				t.Fatal("rejection published/modified DB or left temporary files")
			}
		})
	}
}

func TestBuildUnicodeExcludedCollision(t *testing.T) {
	for _, selected := range []bool{false, true} {
		t.Run(fmt.Sprintf("selected_child=%t", selected), func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "Keep.md", "keep\n")
			buildTestWrite(t, vault, "Café/A.md", "first\n")
			buildTestWrite(t, vault, "Cafe\u0301/B.md", "second\n")
			requireBuildUnicodeCollision(t, vault, "Café")
			excludes := "Café/**"
			if selected {
				excludes = "Café/B.md"
			}
			buildTestWrite(t, vault, "mdhop.toml", fmt.Sprintf("[build]\nexclude_paths = [%q, 'mdhop.toml']\n", excludes))
			_, err := buildStrict(vault)
			if selected {
				if err == nil || !strings.Contains(err.Error(), "ambiguous normalized disk path") {
					t.Fatalf("selected ambiguous ancestor: %v", err)
				}
			} else {
				if err != nil {
					t.Fatalf("excluded collision: %v", err)
				}
				notes := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
				if len(notes) != 1 || notes[0].path != "Keep.md" {
					t.Fatalf("notes = %+v", notes)
				}
			}
		})
	}
}

func TestBuildUnicodeCollisionSkips(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			testBuildUnicodeCollisionSkips(t, mode)
		})
	}
}

func testBuildUnicodeCollisionSkips(t *testing.T, mode linkmodel.WikilinkMode) {
	cases := []struct {
		name, first, second, normalized, firstWarning, secondWarning string
		full                                                         bool
	}{
		{"initial_note", "Café.md", "Cafe\u0301.md", "Café.md", "Cafe\u0301.md", "Café.md", false},
		{"full_asset", "Café.png", "Cafe\u0301.png", "Café.png", "Cafe\u0301.png", "Café.png", true},
		{"incremental_directory", "Café/A.md", "Cafe\u0301/B.md", "Café", "Cafe\u0301/", "Café/", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			locations := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			build := func(full bool) *BuildResult {
				t.Helper()
				result, err := BuildWithMode(vault, full, &mode, nil, locations)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			buildTestWrite(t, vault, "Keep.md", "keep")
			if tc.name != "initial_note" {
				buildTestWrite(t, vault, tc.first, "first")
				requireBuildSkips(t, build(false))
			} else {
				buildTestWrite(t, vault, tc.first, "first")
			}
			buildTestWrite(t, vault, tc.second, "second")
			requireBuildUnicodeCollision(t, vault, tc.normalized)
			requireBuildSkips(t, build(tc.full), tc.firstWarning, tc.secondWarning)
			notes := queryNodes(t, locations.DBPath, linkmodel.NodeTypeNote)
			if len(notes) != 1 || notes[0].path != "Keep.md" {
				t.Fatalf("notes after collision = %v", notes)
			}
			if assets := queryNodes(t, locations.DBPath, linkmodel.NodeTypeAsset); len(assets) != 0 {
				t.Fatalf("assets after collision = %v", assets)
			}
			if err := os.RemoveAll(filepath.Join(vault, strings.Split(tc.second, "/")[0])); err != nil {
				t.Fatal(err)
			}
			requireBuildSkips(t, build(false))
			notes = queryNodes(t, locations.DBPath, linkmodel.NodeTypeNote)
			assets := queryNodes(t, locations.DBPath, linkmodel.NodeTypeAsset)
			if len(notes)+len(assets) != 2 {
				t.Fatalf("remaining entry not restored: notes %v, assets %v", notes, assets)
			}
		})
	}
}

func TestBuildUnicodeCollisionPolicy(t *testing.T) {
	root := t.TempDir()
	spellings := fstest.MapFS{
		"Å":       {Mode: os.ModeDir},
		"A\u030a": {},
		"Å":       {},
	}
	resolver := newVaultDiskPathResolver(root)
	resolver.readDir = func(disk.Path) ([]os.DirEntry, error) {
		return fs.ReadDir(spellings, ".")
	}

	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			inputs := buildInputs{
				root:       disk.Path(root),
				disk:       resolver,
				mode:       mode,
				indexFiles: &indexFileMatcher{},
				scanSkips:  map[string]string{"Å/nested/": "permission denied", "sibling/": "permission denied"},
			}
			paths, err := inputs.collectFileSignatures(testLogicalPaths("Å/child.md"), linkmodel.NodeTypeNote)
			if mode == linkmodel.WikilinkStrict {
				var collision *normalizedDiskPathCollision
				if !errors.As(err, &collision) {
					t.Fatalf("strict collision = %v", err)
				}
				return
			}
			if err != nil || len(paths) != 0 {
				t.Fatalf("collision paths = %v (%v)", paths, err)
			}
			requireBuildSkips(t, inputs.result(nil), "A\u030a", "sibling/", "Å/", "Å")
		})
	}
}
