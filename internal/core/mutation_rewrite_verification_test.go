package core

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMutationRejectsMissingRewrite(t *testing.T) {
	const original = "[A](/old/A.md) [A](/old/A.md)\n"
	const oldLink = "[A](/old/A.md)"
	for _, tc := range []struct {
		name string
		edit string
	}{
		{"line-shift", "\n" + original},
		{"duplicate-missing", oldLink + " `" + oldLink + "`\n"},
		{"fenced", "```\n" + original + "```\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, interruptedMoveFrom, "A\n")
			buildTestWrite(t, vault, "First.md", oldLink+"\n")
			buildTestWrite(t, vault, "Ref.md", original)
			ref := filepath.Join(vault, "Ref.md")
			mtime := setRollbackTestMtime(t, ref)
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			before := mustReadFile(t, index)
			buildTestWrite(t, vault, "Ref.md", tc.edit)
			if err := os.Chtimes(ref, mtime, mtime); err != nil {
				t.Fatal(err)
			}

			result, err := runMutationMove(t, vault, MoveOptions{From: interruptedMoveFrom, To: interruptedMoveTo})
			var missing *missingRewriteLink
			if result != nil || !errors.As(err, &missing) || missing.path != "Ref.md" ||
				missing.line != 1 || missing.raw != oldLink {
				t.Fatalf("move result = %+v, error = %v; want missing Ref.md:1 %q", result, err, oldLink)
			}
			message := err.Error()
			for _, detail := range []string{"Ref.md", "line 1", oldLink} {
				if !strings.Contains(message, detail) {
					t.Fatalf("error %q is missing %q", message, detail)
				}
			}
			assertUnchangedRewriteIndex(t, index, before)
			assertPathAbsent(t, index+mutationRecordSuffix)
			assertPathAbsent(t, filepath.Join(vault, "new"))
			if readVaultFile(t, vault, "First.md") != oldLink+"\n" ||
				readVaultFile(t, vault, "Ref.md") != tc.edit ||
				readVaultFile(t, vault, interruptedMoveFrom) != "A\n" {
				t.Fatal("missing candidate changed the vault")
			}
		})
	}
}

func TestMutationRejectsUnverifiedSavedRewrite(t *testing.T) {
	const ref = "Ref.md"
	const oldLink = "[A](/old/A.md)"
	const newLink = "[A](/new/A.md)"
	const oldMoved = "[B](./B.md)\n"
	const newMoved = "[B](../old/B.md)\n"
	const oldFrontmatter = "---\nlink: '[[A]]'\n---\n"
	const savedText = "\nExternal edit\n"
	for _, tc := range []struct {
		name, command, savedPath, restorePath, candidate, edit string
		remove                                                 bool
	}{
		{"commit-after-save", "move", ref, ref, newLink + " " + newLink + "\n", newLink + " " + oldLink + "\n", false},
		{"moved-outgoing", "move", interruptedMoveTo, interruptedMoveFrom, newMoved, oldMoved + savedText, false},
		{"add-frontmatter", "add", ref, ref, "---\nlink: '[[old/A]]'\n---\n", oldFrontmatter + savedText, false},
		{"disambiguate-unreadable", "disambiguate", ref, ref, "[[old/A]]\n", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, interruptedMoveFrom, oldMoved)
			buildTestWrite(t, vault, "old/B.md", "B\n")
			original := oldLink + " " + oldLink + "\n"
			switch tc.command {
			case "add":
				original = oldFrontmatter
			case "disambiguate":
				original = "[[A]]\n"
			}
			buildTestWrite(t, vault, ref, original)
			if _, err := buildStrict(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			before := mustReadFile(t, index)
			normalExec := rewriteTxExec
			t.Cleanup(func() { rewriteTxExec = normalExec })
			edited := false
			rewriteTxExec = func(tx dbExecer, query string, args ...any) (sql.Result, error) {
				result, err := normalExec(tx, query, args...)
				if err != nil || edited || !strings.HasPrefix(query, "UPDATE nodes SET mtime") {
					return result, err
				}
				edited = true
				path := filepath.Join(vault, tc.savedPath)
				if got := readVaultFile(t, vault, tc.savedPath); got != tc.candidate {
					t.Fatalf("disk after writing and SQL update = %q, want %q", got, tc.candidate)
				}
				if tc.remove {
					return result, os.Remove(path)
				}
				info, err := os.Stat(path)
				if err != nil {
					return result, err
				}
				if err := os.WriteFile(path, []byte(tc.edit), info.Mode().Perm()); err != nil {
					return result, err
				}
				return result, os.Chtimes(path, info.ModTime(), info.ModTime())
			}

			var err error
			switch tc.command {
			case "move":
				_, err = runMutationMove(t, vault, MoveOptions{From: interruptedMoveFrom, To: interruptedMoveTo})
			case "add":
				buildTestWrite(t, vault, "two/A.md", "A2\n")
				_, err = runMutationAdd(t, vault, AddOptions{Files: []string{"two/A.md"}, AutoDisambiguate: true})
			case "disambiguate":
				_, err = runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
			}
			if !edited || err == nil || !strings.Contains(err.Error(), "could not verify saved link rewrites in "+tc.savedPath) {
				t.Fatalf("edit happened = %t, %s error = %v", edited, tc.command, err)
			}
			assertUnchangedRewriteIndex(t, index, before)
			if tc.remove {
				assertPathAbsent(t, filepath.Join(vault, tc.restorePath))
			} else if got := readVaultFile(t, vault, tc.restorePath); got != tc.edit {
				t.Fatalf("external save = %q, want %q", got, tc.edit)
			}
			if tc.command == "move" {
				assertPathAbsent(t, filepath.Join(vault, "new"))
			}
			if record := requireMutationRecord(t, index); record.Op != tc.command {
				t.Fatalf("interruption record = %+v", record)
			}
		})
	}
}

func assertUnchangedRewriteIndex(t *testing.T, index string, before []byte) {
	t.Helper()
	if !bytes.Equal(before, mustReadFile(t, index)) {
		t.Fatal("rejected rewrite changed the index")
	}
}

func TestDirectoryMoveSecondCandidateFailureWritesNothing(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "before/A.md", "A")
	buildTestWrite(t, vault, "before/B.md", "B")
	buildTestWrite(t, vault, "First.md", "[A](/before/A.md)")
	buildTestWrite(t, vault, "Second.md", "[B](/before/B.md)")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "Second.md", "changed [link](missing.md)")
	index := dbPath(vault)
	before := mustReadFile(t, index)
	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "before", ToDir: "after"})
	var missing *missingRewriteLink
	if !errors.As(err, &missing) || missing.path != "Second.md" {
		t.Fatalf("move error = %v, want missing rewrite in Second.md", err)
	}
	assertUnchangedRewriteIndex(t, index, before)
	assertPathAbsent(t, index+mutationRecordSuffix)
	assertPathAbsent(t, filepath.Join(vault, "after"))
	if got := readVaultFile(t, vault, "First.md"); got != "[A](/before/A.md)" {
		t.Fatalf("first candidate was written: %q", got)
	}
}
