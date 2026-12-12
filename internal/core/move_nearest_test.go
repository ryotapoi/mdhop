package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestMoveNearestPreservesSpellingAndFollowsPaths(t *testing.T) {
	for _, command := range []string{"directory", "template"} {
		t.Run(command, func(t *testing.T) {
			const source = "old/sub/Note.md"
			const destination = "new/sub/Note.md"
			const movedBefore = "[[Choice]]\n[home](../Choice.md)\n[[../Choice|old]]\n"
			const movedAfter = "[[Choice]]\n[home](/old/Choice.md)\n[[old/Choice|old]]\n"
			const basenameContent = "---\nrelated: Note\nwiki: \"[[Note]]\"\n---\n![[Note#Part|preview]]\n"
			const pathsBefore = "[[old/sub/Note#Part|text]]\n[link](../../old/sub/Note.md#Part \"Title\")\n"
			const pathsAfter = "[[./Note#Part|text]]\n[link](Note.md#Part \"Title\")\n"
			vault := t.TempDir()
			for path, content := range map[string]string{
				source:             movedBefore,
				"old/Choice.md":    "",
				"new/Choice.md":    "",
				"new/Note.md":      "",
				"old/Index.md":     basenameContent,
				"new/sub/Index.md": pathsBefore,
				"mdhop.toml":       "[meta]\nlink_keys = ['related']\n",
			} {
				writeVaultFile(t, vault, path, content)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, "[[Choice]]", "old/Choice.md", 1)
			requireWikilinkTarget(t, vault, "old/Index.md", "Note", source, 2)

			if command == "directory" {
				if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old/sub", ToDir: "new/sub"}); err != nil {
					t.Fatal(err)
				}
			} else {
				before := mustReadFile(t, dbPath(vault))
				opts := MoveTemplateOptions{From: source, Template: "new/sub/{basename}"}
				plan, err := PlanMoveTemplate(vault, opts)
				if err != nil || !reflect.DeepEqual(plan.Moved, []MovedFile{{From: source, To: destination}}) {
					t.Fatalf("template preview = %+v (%v)", plan, err)
				}
				if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
					t.Fatal("template preview changed the index")
				}
				if got := readVaultFile(t, vault, "new/sub/Index.md"); got != pathsBefore {
					t.Fatalf("template preview changed link source: %q", got)
				}
				if _, err := runMutationMoveTemplate(t, vault, opts); err != nil {
					t.Fatal(err)
				}
			}
			for path, want := range map[string]string{destination: movedAfter, "old/Index.md": basenameContent, "new/sub/Index.md": pathsAfter} {
				if got := readVaultFile(t, vault, path); got != want {
					t.Fatalf("content in %s = %q, want %q", path, got, want)
				}
			}
			requireWikilinkTarget(t, vault, destination, "[[Choice]]", "new/Choice.md", 1)
			requireWikilinkTarget(t, vault, destination, "[home](/old/Choice.md)", "old/Choice.md", 2)
			requireWikilinkTarget(t, vault, destination, "[[old/Choice|old]]", "old/Choice.md", 3)
			requireWikilinkTarget(t, vault, "old/Index.md", "Note", "new/Note.md", 2)
			requireWikilinkTarget(t, vault, "old/Index.md", "[[Note]]", "new/Note.md", 3)
			requireWikilinkTarget(t, vault, "old/Index.md", "[[Note#Part|preview]]", "new/Note.md", 5)
			requireWikilinkTarget(t, vault, "new/sub/Index.md", "[[./Note#Part|text]]", destination, 1)
			requireWikilinkTarget(t, vault, "new/sub/Index.md", "[link](Note.md#Part \"Title\")", destination, 2)
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := readMutationLinks(t, dbPath(vault)), readMutationLinks(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("post-move links = %+v, full build = %+v", got, want)
			}
		})
	}
}

func TestMoveNearestKeepsNonRewritablePathGuard(t *testing.T) {
	for _, source := range []string{
		"---\nrelated: old/Note\n---\n",
		"[link][ref]\n\n[ref]: old/Note.md\n",
	} {
		t.Run(source, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'nearest'\n[meta]\nlink_keys = ['related']\n")
			writeVaultFile(t, vault, "Index.md", source)
			writeVaultFile(t, vault, "old/Note.md", "# Note\n")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, dbPath(vault))
			_, err := runMutationMove(t, vault, MoveOptions{From: "old/Note.md", To: "new/Note.md"})
			if err == nil || !strings.Contains(err.Error(), "non-rewritable link") {
				t.Fatalf("move error = %v", err)
			}
			if got := readVaultFile(t, vault, "old/Note.md"); got != "# Note\n" {
				t.Fatalf("source note changed: %q", got)
			}
			if _, err := os.Stat(filepath.Join(vault, "new", "Note.md")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("destination exists or failed to stat: %v", err)
			}
			if got := readVaultFile(t, vault, "Index.md"); got != source || !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
				t.Fatal("rejected move changed links or the index")
			}
		})
	}
}

func TestMoveNearestIndexesObservedDestinationSpelling(t *testing.T) {
	for _, command := range []string{"move", "template after disk move"} {
		t.Run(command, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "From.md", "")
			writeVaultFile(t, vault, "Index.md", "[[/From]]\n")
			writeVaultFile(t, vault, "Archive/Other.md", "")
			requestedParent := "Archive"
			if filesystemAliasesNormalizedNames(t, vault, "Archive", "archive") {
				requestedParent = "archive"
			}
			const leaf = "Cafe\u0301.md"
			const expected = "Archive/Café.md"
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			switch command {
			case "move":
				if _, err := runMutationMove(t, vault, MoveOptions{From: "From.md", To: requestedParent + "/" + leaf}); err != nil {
					t.Fatal(err)
				}
			case "template after disk move":
				if err := os.Rename(filepath.Join(vault, "From.md"), filepath.Join(vault, "Archive", leaf)); err != nil {
					t.Fatal(err)
				}
				opts := MoveTemplateOptions{From: "From.md", Template: requestedParent + "/Café.md"}
				plan, err := PlanMoveTemplate(vault, opts)
				if err != nil || !reflect.DeepEqual(plan.Moved, []MovedFile{{From: "From.md", To: expected}}) {
					t.Fatalf("preview = %+v (%v), want %q", plan, err, expected)
				}
				if _, err := runMutationMoveTemplate(t, vault, opts); err != nil {
					t.Fatal(err)
				}
			}
			requireWikilinkTarget(t, vault, "Index.md", "[[Archive/Café]]", expected, 1)
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			readSpellings := func(path string) map[vaultpath.Path]string {
				db := openTestDB(t, path)
				defer db.Close()
				spellings, err := loadNearestPathSpellings(db)
				if err != nil {
					t.Fatal(err)
				}
				return spellings
			}
			if got, want := readSpellings(dbPath(vault)), readSpellings(full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("post-move original path spellings = %+v, full build = %+v", got, want)
			}
		})
	}
}

func TestMoveNearestReindexesSharedWrites(t *testing.T) {
	const before = "[link](Target.md)\n"
	const after = "[link](New.md)\n"
	for _, conflict := range []bool{false, true} {
		name := "compatible"
		if conflict {
			name = "explicit target conflict"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			for path, content := range map[string]string{
				"docs/Note.md": before, "docs/Target.md": "", "aliases/Other.md": "",
			} {
				writeVaultFile(t, vault, path, content)
			}
			for _, alias := range []string{"aliases/Alias.md", "aliases/mirror.txt"} {
				if err := os.Symlink("../docs/Note.md", filepath.Join(vault, alias)); err != nil {
					t.Fatal(err)
				}
			}
			if conflict {
				writeVaultFile(t, vault, "aliases/Target.md", "")
			} else if err := os.Symlink("Note.md", filepath.Join(vault, "docs", "Direct.md")); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			originalIndex := mustReadFile(t, dbPath(vault))
			_, err := runMutationMove(t, vault, MoveOptions{From: "docs/Target.md", To: "docs/New.md"})
			if conflict {
				if err == nil || !strings.Contains(err.Error(), "aliases/Target.md") {
					t.Fatalf("move error = %v", err)
				}
				if !bytes.Equal(originalIndex, mustReadFile(t, dbPath(vault))) || readVaultFile(t, vault, "docs/Note.md") != before {
					t.Fatal("rejected move changed the index or rewritten note")
				}
				if _, err := os.Stat(filepath.Join(vault, "docs/Target.md")); err != nil {
					t.Fatal(err)
				}
				assertPathAbsent(t, filepath.Join(vault, "docs/New.md"))
				assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := readVaultFile(t, vault, "aliases/Alias.md"); got != after {
				t.Fatalf("shared file content = %q, want %q", got, after)
			}
			requireWikilinkTarget(t, vault, "docs/Note.md", "[link](New.md)", "docs/New.md", 1)
			requireWikilinkTarget(t, vault, "docs/Direct.md", "[link](New.md)", "docs/New.md", 1)
			requireWikilinkTarget(t, vault, "aliases/Alias.md", "[link](New.md)", "", 1)
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("shared write index = %v, full build = %v", got, want)
			}
		})
	}
}

func TestMoveTemplateNearestIndexesDestinationSymlinkContent(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
	}{
		{"same content and signature", "same\n", "same\n"},
		{"different content", "---\nstate: draft\n---\n[[A]]\n", "---\nstate: done\n---\n[[B]]\nExtra line\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			for path, content := range map[string]string{
				"old/Real.md": tc.before, "new/Real.md": tc.after, "A.md": "", "B.md": "",
			} {
				writeVaultFile(t, vault, path, content)
			}
			const source, destination = "old/Alias.md", "new/Alias.md"
			if err := os.Symlink("Real.md", filepath.Join(vault, source)); err != nil {
				t.Fatal(err)
			}
			first, err := os.Stat(filepath.Join(vault, "old", "Real.md"))
			if err != nil {
				t.Fatal(err)
			}
			last, err := os.Stat(filepath.Join(vault, "new", "Real.md"))
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(first, last) {
				t.Fatal("fixture refers to the same file before and after rename")
			}
			if err := os.Chtimes(filepath.Join(vault, "new", "Real.md"), first.ModTime(), first.ModTime()); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, dbPath(vault))
			opts := MoveTemplateOptions{From: source, Template: destination}
			preview, err := PlanMoveTemplate(vault, opts)
			if err != nil || !reflect.DeepEqual(preview.Moved, []MovedFile{{From: source, To: destination}}) {
				t.Fatalf("preview = %+v, %v", preview, err)
			}
			if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
				t.Fatal("preview changed the index")
			}
			assertPathAbsent(t, filepath.Join(vault, destination))
			result, err := runMutationMoveTemplate(t, vault, opts)
			if err != nil || !reflect.DeepEqual(preview.Moved, result.Moved) {
				t.Fatalf("move = %+v, %v", result, err)
			}
			assertPathAbsent(t, filepath.Join(vault, source))
			if raw, err := os.Readlink(filepath.Join(vault, destination)); err != nil || raw != "Real.md" {
				t.Fatalf("moved symlink = %q, %v", raw, err)
			}
			if got := readVaultFile(t, vault, destination); got != tc.after {
				t.Fatalf("moved note = %q, want %q", got, tc.after)
			}
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("moved index = %v, full build = %v", got, want)
			}
		})
	}
}

func TestMoveNearestReindexesSharedOutgoingRewrite(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "docs/Note.md", "[link](Target.md)\n")
	writeVaultFile(t, vault, "docs/Target.md", "")
	writeVaultFile(t, vault, "other/Target.md", "")
	if err := os.Symlink("../docs/Note.md", filepath.Join(vault, "docs/Alias.md")); err != nil {
		t.Fatal(err)
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "docs/Alias.md", To: "other/Alias.md"}); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"docs/Note.md", "other/Alias.md"} {
		requireWikilinkTarget(t, vault, source, "[link](/docs/Target.md)", "docs/Target.md", 1)
	}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("shared outgoing write index = %v, full build = %v", got, want)
	}
}

func TestMoveDirNearestIndexesDestinationSymlinkContent(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"mdhop.toml": "[build]\nexclude_paths = ['a/Peer.md']\n",
		"a/Peer.md":  "[[A]]\n",
		"a/Other.md": "",
		"b/Peer.md":  "[[B]]\nExtra line\n",
		"A.md":       "",
		"B.md":       "",
	} {
		writeVaultFile(t, vault, path, content)
	}
	if err := os.Symlink("Peer.md", filepath.Join(vault, "a", "Alias.md")); err != nil {
		t.Fatal(err)
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "a", ToDir: "b"}); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "b/Alias.md", "[[B]]", "B.md", 1)
	for _, name := range []string{"Alias.md", "Other.md"} {
		assertPathAbsent(t, filepath.Join(vault, "a", name))
	}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("directory move index = %v, full build = %v", got, want)
	}
}

func TestMoveTemplateNearestAgreesOnSharedRewrite(t *testing.T) {
	for _, tc := range []struct {
		name, content, want string
	}{
		{"shared Markdown path", "[t](/old/T.md)\n", "[t](/new/T.md)\n"},
		{"shared wikilink path", "[[old/T#Heading|text]]\n", "[[new/T#Heading|text]]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "Note.md", tc.content)
			writeVaultFile(t, vault, "old/T.md", "# Heading\n")
			if err := os.Mkdir(filepath.Join(vault, "new"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../Note.md", filepath.Join(vault, "new", "Alias.md")); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			originalDB := mustReadFile(t, dbPath(vault))
			requireOriginal := func() {
				t.Helper()
				if readVaultFile(t, vault, "Note.md") != tc.content || readVaultFile(t, vault, "old/T.md") != "# Heading\n" ||
					!bytes.Equal(originalDB, mustReadFile(t, dbPath(vault))) {
					t.Fatal("move changed file contents or index")
				}
				assertPathAbsent(t, filepath.Join(vault, "new", "T.md"))
				assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
			}
			opts := MoveTemplateOptions{From: "old/T.md", Template: "new/T.md"}
			preview, previewErr := PlanMoveTemplate(vault, opts)
			requireOriginal()
			actual, actualErr := runMutationMoveTemplate(t, vault, opts)
			if previewErr != nil || actualErr != nil || !reflect.DeepEqual(preview.Moved, actual.Moved) {
				t.Fatalf("preview = %+v (%v), execution = %+v (%v)", preview, previewErr, actual, actualErr)
			}
			if got := readVaultFile(t, vault, "Note.md"); got != tc.want {
				t.Fatalf("shared rewrite = %q, want %q", got, tc.want)
			}
			raw := strings.TrimSpace(tc.want)
			if len(actual.Rewritten) != 2 || actual.Rewritten[0].NewLink != raw || actual.Rewritten[1].NewLink != raw {
				t.Fatalf("reported shared rewrites = %+v", actual.Rewritten)
			}
			for _, source := range []string{"Note.md", "new/Alias.md"} {
				requireWikilinkTarget(t, vault, source, raw, "new/T.md", 1)
			}
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("shared rewrite index = %v, full build = %v", got, want)
			}
		})
	}
}

func TestMoveTemplateNearestRejectsIncompatibleSharedRewrite(t *testing.T) {
	vault := t.TempDir()
	const shared = "---\ndest: shared\n---\n[t](T.md)\n"
	writeVaultFile(t, vault, "Shared.txt", shared)
	writeVaultFile(t, vault, "old/a/T.md", "---\ndest: left\n---\n")
	writeVaultFile(t, vault, "old/b/T.md", "---\ndest: right\n---\n")
	for _, name := range []string{"old/a/A.md", "old/b/B.md"} {
		if err := os.Symlink(filepath.Join(vault, "Shared.txt"), filepath.Join(vault, name)); err != nil {
			t.Fatal(err)
		}
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	original := mustReadFile(t, dbPath(vault))
	opts := MoveTemplateOptions{From: "old", Template: "new/{dest}/{basename}", Directory: true}
	_, previewErr := PlanMoveTemplate(vault, opts)
	_, actualErr := runMutationMoveTemplate(t, vault, opts)
	if previewErr == nil || !strings.Contains(previewErr.Error(), "conflicting link rewrites for shared file") ||
		actualErr == nil || previewErr.Error() != actualErr.Error() {
		t.Fatalf("preview error = %v, execution error = %v", previewErr, actualErr)
	}
	if readVaultFile(t, vault, "Shared.txt") != shared || !bytes.Equal(original, mustReadFile(t, dbPath(vault))) {
		t.Fatal("rejected move changed shared file contents or the index")
	}
	for _, path := range []string{"old/a/A.md", "old/b/B.md", "old/a/T.md", "old/b/T.md"} {
		if _, err := os.Lstat(filepath.Join(vault, path)); err != nil {
			t.Fatal(err)
		}
	}
	assertPathAbsent(t, filepath.Join(vault, "new"))
	assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
}
