package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestContractStrictMovePinsAmbiguousWikilinksUntilExplicitSimplify(t *testing.T) {
	vault := newStrictMoveVault(t, map[string]string{
		"old/N.md":  "",
		"Reader.md": "[[N]]\n",
		"MoveMe.md": "[[N]]\n[N](/old/N.md#Heading)\n",
	})
	if _, err := runMutationMove(t, vault, MoveOptions{From: "MoveMe.md", To: "new/N.md"}); err != nil {
		t.Fatal(err)
	}
	const pinned = "[[old/N]]\n"
	for file, want := range map[string]string{
		"Reader.md": pinned,
		"new/N.md":  pinned + "[N](/old/N.md#Heading)\n",
	} {
		if got := readVaultFile(t, vault, file); got != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
		requireWikilinkTarget(t, vault, file, "[[old/N]]", "old/N.md", 1)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "new/N.md", To: "new/Other.md"}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, "Reader.md"); got != pinned {
		t.Fatalf("removing the ambiguity shortened Reader.md to %q", got)
	}
	if _, err := Simplify(vault, SimplifyOptions{Files: []string{"Reader.md"}}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, "Reader.md"); got != "[[N]]\n" {
		t.Errorf("explicit simplify left Reader.md as %q", got)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Reader.md", "[[N]]", "old/N.md", 1)
}

func TestContractQueryByNameRejectsAmbiguityInNearestAndOff(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			for _, path := range []string{"N.md", "a/N.md"} {
				writeVaultFile(t, vault, path, "")
			}
			if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := Query(vault, EntrySpec{Name: "N"}, QueryOptions{}); !errors.Is(err, ErrAmbiguousName) {
				t.Errorf("ambiguous query name returned %v, want ErrAmbiguousName", err)
			}
			if result, err := Query(vault, EntrySpec{File: "N.md"}, QueryOptions{}); err != nil || result.Entry.Path != "N.md" {
				t.Errorf("explicit query entry returned %+v, %v", result, err)
			}
		})
	}
}

func TestContractFullBuildRecoversMissingModeWithExplicitNearestOrOff(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "A.md", "[[B]]\n")
			writeVaultFile(t, vault, "B.md", "")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			db := openTestDB(t, dbPath(vault))
			_, err := db.Exec("DELETE FROM index_settings")
			if closeErr := db.Close(); err != nil || closeErr != nil {
				t.Fatalf("removing the saved mode: %v, close: %v", err, closeErr)
			}
			if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkMode(t, vault, mode)
			if mode == linkmodel.WikilinkNearest {
				requireWikilinkTarget(t, vault, "A.md", "[[B]]", "B.md", 1)
			} else if count := indexedOutgoingCount(t, vault, "A.md"); count != 0 {
				t.Errorf("off rebuild indexed literal brackets: %+v", count)
			}
		})
	}
}

func TestContractOffScanRejectsIncompatibleSharedRewrites(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		run       func(string, bool) error
	}{
		{"simplify", "[N](/a/N.md)", func(vault string, dryRun bool) error {
			_, err := Simplify(vault, SimplifyOptions{DryRun: dryRun, Files: []string{"a/Source.md"}})
			return err
		}},
		{"repair", "[photo](./photo.png)", func(vault string, dryRun bool) error {
			_, err := Repair(vault, RepairOptions{DryRun: dryRun, Path: []string{"a/Source.md"}})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "mdhop.toml", "[build]\nwikilink_mode='off'\n")
			writeVaultFile(t, vault, "a/Source.md", tc.raw+"\n")
			for _, path := range []string{"a/N.md", "b/N.md", "b/photo.png", "top/photo.png.md"} {
				writeVaultFile(t, vault, path, "")
			}
			if err := os.Symlink("../a/Source.md", filepath.Join(vault, "b", "Source.md")); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			for _, dryRun := range []bool{true, false} {
				testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
					if err := tc.run(vault, dryRun); err == nil {
						t.Errorf("%s with dry-run=%t accepted conflicting rewrites of a shared file", tc.name, dryRun)
					}
				})
			}
		})
	}
}

func TestContractMoveRejectsEmptyDestinationBasename(t *testing.T) {
	for _, path := range []string{"new/.md", "new/.mD"} {
		t.Run(path, func(t *testing.T) {
			vault := referenceVault(t, map[string]string{
				"Note.md":      "---\ndestination: " + filepath.Base(path) + "\n---\n",
				"Reader.md":    "[[Note]]\n",
				"dir/Bad.md":   "---\ndestination: " + filepath.Base(path) + "\n---\n",
				"dir/Valid.md": "---\ndestination: valid.md\n---\n",
			})
			opts := MoveTemplateOptions{From: "Note.md", Template: "new/{destination}"}
			batch := MoveTemplateOptions{From: "dir", Template: "new/{destination}", Directory: true}
			for _, tc := range []struct {
				name string
				run  func(*testing.T) error
			}{
				{"single", func(t *testing.T) error {
					_, err := runMutationMove(t, vault, MoveOptions{From: "Note.md", To: path})
					return err
				}},
				{"single-dry-run", func(t *testing.T) error {
					_, err := PlanMove(vault, MoveOptions{From: "Note.md", To: path})
					return err
				}},
				{"template", func(t *testing.T) error {
					_, err := runMutationMoveTemplate(t, vault, opts)
					return err
				}},
				{"template-dry-run", func(t *testing.T) error {
					_, err := PlanMoveTemplate(vault, opts)
					return err
				}},
				{"batch", func(t *testing.T) error {
					_, err := runMutationMoveTemplate(t, vault, batch)
					return err
				}},
				{"batch-dry-run", func(t *testing.T) error {
					_, err := PlanMoveTemplate(vault, batch)
					return err
				}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
						want := "move destination note has an empty basename: " + path
						if err := tc.run(t); err == nil || !strings.Contains(err.Error(), want) {
							t.Errorf("move error = %v, want %q", err, want)
						}
					})
				})
			}
		})
	}
}
