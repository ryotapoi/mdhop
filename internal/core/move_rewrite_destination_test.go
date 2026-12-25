package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestMoveTemplateNearestUsesExistingPostRenameReferent(t *testing.T) {
	for _, test := range []struct {
		name        string
		newBody     string
		conflicting bool
	}{
		{name: "ready", newBody: "[t](/old/T.md)\n"},
		{name: "conflict", newBody: "[t](T.md)\n", conflicting: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			vault := t.TempDir()
			const original = "[t](T.md)\n"
			for path, content := range map[string]string{
				"old/Real.md": original, "new/Real.md": test.newBody,
				"old/T.md": "", "new/T.md": "",
			} {
				writeVaultFile(t, vault, path, content)
			}
			const source, destination = "old/Alias.md", "new/Alias.md"
			if err := os.Symlink("Real.md", filepath.Join(vault, source)); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			stat := func(path string) fileSignature {
				t.Helper()
				info, err := os.Stat(filepath.Join(vault, path))
				if err != nil {
					t.Fatal(err)
				}
				return signatureOf(info)
			}
			oldSignature, newSignature := stat("old/Real.md"), stat("new/Real.md")
			checkBodies := func() {
				t.Helper()
				if readVaultFile(t, vault, "old/Real.md") != original || readVaultFile(t, vault, "new/Real.md") != test.newBody ||
					stat("old/Real.md") != oldSignature || stat("new/Real.md") != newSignature {
					t.Fatal("move changed a symlink referent's content or signature")
				}
			}

			index := dbPath(vault)
			opts := MoveTemplateOptions{From: source, Template: destination}
			var preview *MoveDirResult
			var previewErr error
			testutil.AssertVaultUntouched(t, vault, index, func() {
				preview, previewErr = PlanMoveTemplate(vault, opts)
			})
			if test.conflicting {
				testutil.AssertVaultUntouched(t, vault, index, func() {
					_, executeErr := runMutationMoveTemplate(t, vault, opts)
					if previewErr == nil || executeErr == nil || previewErr.Error() != executeErr.Error() ||
						!strings.Contains(executeErr.Error(), "does not preserve the planned link rewrites") {
						t.Fatalf("preview error = %v, execution error = %v", previewErr, executeErr)
					}
				})
				return
			}
			execution, executeErr := runMutationMoveTemplate(t, vault, opts)
			checkBodies()
			assertPathAbsent(t, index+mutationRecordSuffix)
			if previewErr != nil || executeErr != nil || !reflect.DeepEqual(preview.Moved, execution.Moved) || len(execution.Rewritten) != 0 {
				t.Fatalf("preview = %+v (%v), execution = %+v (%v)", preview, previewErr, execution, executeErr)
			}
			if raw, err := os.Readlink(filepath.Join(vault, destination)); err != nil || raw != "Real.md" {
				t.Fatalf("moved symlink = %q, %v", raw, err)
			}
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("move index = %v, full build = %v", got, want)
			}
		})
	}
}

func TestMoveDirNearestProjectsSharedRewriteWhenReferentAlsoMoves(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "old/Real.md", "[[old/T]]\n")
	writeVaultFile(t, vault, "old/T.md", "")
	if err := os.Symlink("Real.md", filepath.Join(vault, "old", "Alias.md")); err != nil {
		t.Fatal(err)
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"}); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"new/Alias.md", "new/Real.md"} {
		requireWikilinkTarget(t, vault, source, strings.TrimSpace(readVaultFile(t, vault, source)), "new/T.md", 1)
	}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("directory move index = %v, full build = %v", got, want)
	}
}

func TestMoveTemplateNearestProjectsSymlinkBeforeParentTraversal(t *testing.T) {
	vault := t.TempDir()
	files := map[string]string{
		"old/Real.md": "[t](T.md)\n", "new/Real.md": "[t](T.md)\n",
		"physical/Real.md": "[t](/old/T.md)\n",
		"old/T.md":         "", "new/T.md": "",
	}
	for path, content := range files {
		writeVaultFile(t, vault, path, content)
	}
	for _, path := range []string{"old/Parent", "physical/deep"} {
		if err := os.Mkdir(filepath.Join(vault, path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../physical/deep", filepath.Join(vault, "new", "Parent")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Parent/../Real.md", filepath.Join(vault, "old", "Alias.md")); err != nil {
		t.Fatal(err)
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	opts := MoveTemplateOptions{From: "old/Alias.md", Template: "new/Alias.md"}
	preview, err := PlanMoveTemplate(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	result, err := runMutationMoveTemplate(t, vault, opts)
	if err != nil || !reflect.DeepEqual(preview.Moved, result.Moved) || len(result.Rewritten) != 0 {
		t.Fatalf("preview = %+v, move = %+v, %v", preview, result, err)
	}
	for path, want := range files {
		if got := readVaultFile(t, vault, path); got != want {
			t.Fatalf("move changed %s to %q", path, got)
		}
	}
	requireWikilinkTarget(t, vault, "new/Alias.md", "[t](/old/T.md)", "old/T.md", 1)
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("move index = %v, full build = %v", got, want)
	}
}

func TestMoveNearestProjectsReferentUsingFilesystemSpelling(t *testing.T) {
	for _, test := range []struct {
		name, relative, raw string
		template, unicode   bool
	}{
		{name: "directory", relative: "Real.md", raw: "REAL.md"},
		{name: "template", relative: "Real.md", raw: "REAL.md", template: true},
		{name: "nested directory", relative: "notes/Real.md", raw: "NOTES/REAL.md"},
		{name: "unicode directory", relative: "Réal.md", raw: "Re\u0301al.md", unicode: true},
		{name: "unicode template", relative: "Réal.md", raw: "Re\u0301al.md", template: true, unicode: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			vault := t.TempDir()
			relative, raw := test.relative, test.raw
			writeVaultFile(t, vault, "old/"+relative, "[[old/T]]\n")
			writeVaultFile(t, vault, "old/T.md", "")
			_, lookupErr := os.Stat(filepath.Join(vault, "old", raw))
			sameSpelling := lookupErr == nil
			if !sameSpelling {
				if !os.IsNotExist(lookupErr) {
					t.Fatal(lookupErr)
				}
				if test.unicode {
					t.Skip("filesystem distinguishes Unicode spellings of the same logical path")
				}
				writeVaultFile(t, vault, "old/"+raw, "[[old/UPPER]]\n")
				writeVaultFile(t, vault, "old/UPPER.md", "")
			}
			if err := os.Symlink(raw, filepath.Join(vault, "old", "Alias.md")); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, dbPath(vault))
			if test.template {
				opts := MoveTemplateOptions{From: "old", Template: "new/{basename}", Directory: true}
				preview, err := PlanMoveTemplate(vault, opts)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
					t.Fatal("preview changed the index")
				}
				assertPathAbsent(t, filepath.Join(vault, "new"))
				result, err := runMutationMoveTemplate(t, vault, opts)
				if err != nil || !reflect.DeepEqual(preview.Moved, result.Moved) {
					t.Fatalf("preview = %+v, move = %+v, %v", preview, result, err)
				}
			} else if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"}); err != nil {
				t.Fatal(err)
			}

			aliasPath := filepath.Join(vault, "new", "Alias.md")
			if spelling, err := os.Readlink(aliasPath); err != nil || spelling != raw {
				t.Fatalf("moved symlink = %q, %v; want %q", spelling, err, raw)
			}
			assertPathAbsent(t, filepath.Join(vault, "old", "Alias.md"))
			if sameSpelling {
				requireWikilinkTarget(t, vault, "new/Alias.md", strings.TrimSpace(readVaultFile(t, vault, "new/Alias.md")), "new/T.md", 1)
			} else {
				requireWikilinkTarget(t, vault, "new/Alias.md", strings.TrimSpace(readVaultFile(t, vault, "new/Alias.md")), "new/UPPER.md", 1)
			}
			requireWikilinkTarget(t, vault, "new/"+relative, strings.TrimSpace(readVaultFile(t, vault, "new/"+relative)), "new/T.md", 1)
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("move index = %v, full build = %v", got, want)
			}
		})
	}
}

func TestMoveDirNearestProjectsParentTraversal(t *testing.T) {
	for _, test := range []struct {
		name   string
		create bool
	}{
		{name: "planned intermediate directory", create: true},
		{name: "missing intermediate directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			vault := t.TempDir()
			const original = "[[old/T]]\n"
			writeVaultFile(t, vault, "old/Real.md", original)
			writeVaultFile(t, vault, "old/T.md", "")
			if test.create {
				writeVaultFile(t, vault, "old/sub/Keep.md", "")
			} else if err := os.Mkdir(filepath.Join(vault, "old", "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			const raw = "sub/../Real.md"
			if err := os.Symlink(raw, filepath.Join(vault, "old", "Alias.md")); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			opts := MoveDirOptions{FromDir: "old", ToDir: "new"}
			if !test.create {
				testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
					_, err := runMutationMoveDir(t, vault, opts)
					if err == nil || !strings.Contains(err.Error(), "cannot plan link rewrites") {
						t.Fatalf("move with missing intermediate directory: %v", err)
					}
				})
				return
			}
			_, err := runMutationMoveDir(t, vault, opts)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.Readlink(filepath.Join(vault, "new", "Alias.md")); err != nil || got != raw {
				t.Fatalf("moved symlink = %q, %v; want %q", got, err, raw)
			}
			for _, source := range []string{"new/Alias.md", "new/Real.md"} {
				requireWikilinkTarget(t, vault, source, "[[./T]]", "new/T.md", 1)
			}
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("move index = %v, full build = %v", got, want)
			}
		})
	}
}

func TestPlanMoveNearestReadsProjectedSymlinkBasenameOccurrences(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		line          int
	}{
		{name: "different line", content: "\n[[X|new]]\n", line: 2},
		{name: "absent occurrence", content: "No link\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			for path, body := range map[string]string{
				"src/Content.md": "[[X]]\n", "new/Content.md": tc.content,
				"src/X.md": "", "new/X.md": "",
			} {
				writeVaultFile(t, vault, path, body)
			}
			const source, destination = "src/Alias.md", "new/Alias.md"
			if err := os.Symlink("Content.md", filepath.Join(vault, source)); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, "[[X]]", "src/X.md", 1)
			opts := MoveOptions{From: source, To: destination}
			var preview *MoveResult
			testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
				var err error
				preview, err = PlanMove(vault, opts)
				if err != nil {
					t.Fatal(err)
				}
			})
			want := []RetargetedLink{}
			if tc.line != 0 {
				target := "new/X.md"
				want = append(want, RetargetedLink{
					SourcePath: destination, Line: tc.line, RawLink: "[[X|new]]", Name: "X",
					OldTarget: "src/X.md", NewTarget: &target,
				})
			}
			if !reflect.DeepEqual(preview.Retargeted, want) || len(preview.Rewritten) != 0 {
				t.Fatalf("preview = %+v, want retargeted %+v and no rewrites", preview, want)
			}
			execution, err := runMutationMove(t, vault, opts)
			if err != nil || !reflect.DeepEqual(execution.Rewritten, preview.Rewritten) {
				t.Fatalf("execution = %+v (%v), preview = %+v", execution, err, preview)
			}
			if got := readVaultFile(t, vault, destination); got != tc.content {
				t.Fatalf("moved symlink content = %q, want %q", got, tc.content)
			}
			if tc.line != 0 {
				requireWikilinkTarget(t, vault, destination, "[[X|new]]", "new/X.md", tc.line)
			} else if count := indexedOutgoingCount(t, vault, destination); count != 0 {
				t.Fatalf("destination indexed links: %+v", count)
			}
		})
	}
}

func TestProjectedEntryDistinguishesFutureDirectoryFromCurrentBacking(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "Source.md")
	buildTestWrite(t, dir, "Source.md", "# content")
	destination := filepath.Join(dir, "future", "Moved.md")
	projection, err := projectMovedEntries([]mutation.Rename{{FromDisk: disk.FromOS(source), ToDisk: disk.FromOS(destination)}})
	if err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path    string
		future  string
		backing string
	}{
		{filepath.Dir(destination), filepath.Join(physical, "future"), ""},
		{destination, filepath.Join(physical, "future", "Moved.md"), filepath.Join(physical, "Source.md")},
	} {
		follows := 0
		got, err := projection.resolve(disk.FromOS(tc.path), &follows)
		if err != nil || got.future.String() != tc.future || got.backing.IsSelected() != (tc.backing != "") || got.backing.Value().String() != tc.backing {
			t.Errorf("project(%q) = %+v, %v, want future %q with backing %q", tc.path, got, err, tc.future, tc.backing)
		}
	}
}
