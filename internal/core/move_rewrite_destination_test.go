package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
			mode := WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, dbPath(vault))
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

			opts := MoveTemplateOptions{From: source, Template: destination}
			preview, previewErr := PlanMoveTemplate(vault, opts)
			checkBodies()
			assertPathAbsent(t, filepath.Join(vault, destination))
			if !bytes.Equal(mustReadFile(t, dbPath(vault)), before) {
				t.Fatal("preview changed the index")
			}
			execution, executeErr := MoveTemplate(vault, opts)
			checkBodies()
			assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
			if test.conflicting {
				if previewErr == nil || executeErr == nil || previewErr.Error() != executeErr.Error() ||
					!strings.Contains(executeErr.Error(), "does not preserve the planned link rewrites") {
					t.Fatalf("preview error = %v, execution error = %v", previewErr, executeErr)
				}
				assertPathAbsent(t, filepath.Join(vault, destination))
				if !bytes.Equal(mustReadFile(t, dbPath(vault)), before) {
					t.Fatal("rejection changed the index")
				}
				return
			}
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
	mode := WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveDir(vault, MoveDirOptions{FromDir: "old", ToDir: "new"}); err != nil {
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
	mode := WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	opts := MoveTemplateOptions{From: "old/Alias.md", Template: "new/Alias.md"}
	preview, err := PlanMoveTemplate(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	result, err := MoveTemplate(vault, opts)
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
			mode := WikilinkNearest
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
				result, err := MoveTemplate(vault, opts)
				if err != nil || !reflect.DeepEqual(preview.Moved, result.Moved) {
					t.Fatalf("preview = %+v, move = %+v, %v", preview, result, err)
				}
			} else if _, err := MoveDir(vault, MoveDirOptions{FromDir: "old", ToDir: "new"}); err != nil {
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
			mode := WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, dbPath(vault))
			_, err := MoveDir(vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
			if !test.create {
				if err == nil || !strings.Contains(err.Error(), "cannot plan link rewrites") {
					t.Fatalf("move with missing intermediate directory: %v", err)
				}
				assertPathAbsent(t, filepath.Join(vault, "new"))
				assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
				if got := readVaultFile(t, vault, "old/Alias.md"); got != original || !bytes.Equal(mustReadFile(t, dbPath(vault)), before) {
					t.Fatal("rejected move changed source content or index")
				}
				return
			}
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
