package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestMutationRollbackAfterReadOnlyWrite(t *testing.T) {
	for _, command := range []string{"move", "set"} {
		t.Run(command, func(t *testing.T) {
			vault := t.TempDir()
			index := filepath.Join(t.TempDir(), "index.sqlite")
			location := Locations{DBPath: index}
			const link = "[[Old]]\n"
			writeStatusFile(t, vault, "A.md", link)
			writeStatusFile(t, vault, "B.md", link)
			writeStatusFile(t, vault, "Old.md", "old\n")
			if _, err := buildStrict(vault, location); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, index)
			readOnly := filepath.Join(vault, "B.md")
			if err := os.Chmod(readOnly, 0o444); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(readOnly, 0o644)
			probe, err := os.OpenFile(readOnly, os.O_WRONLY, 0)
			if err == nil {
				probe.Close()
				t.Skip("chmod 0444 does not prevent writes in this environment")
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}

			switch command {
			case "move":
				_, err = runMutationMove(t, vault, MoveOptions{From: "Old.md", To: "New.md"}, location)
			case "set":
				_, err = runMutationSet(t, vault, SetOptions{File: "B.md", Key: "status", Value: SetScalar("ready")}, location)
			}
			if !errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "rollback failed") {
				t.Errorf("expected only a permission error, got %v", err)
			}
			for _, path := range []string{"A.md", "B.md"} {
				if got := mustReadFile(t, filepath.Join(vault, path)); string(got) != link {
					t.Errorf("%s = %q, want %q", path, got, link)
				}
			}
			if got := mustReadFile(t, filepath.Join(vault, "Old.md")); string(got) != "old\n" {
				t.Errorf("Old.md = %q", got)
			}
			assertPathAbsent(t, filepath.Join(vault, "New.md"))
			assertPathAbsent(t, index+mutationRecordSuffix)
			if !bytes.Equal(before, mustReadFile(t, index)) {
				t.Error("index changed after failed mutation")
			}
		})
	}
}

func TestMoveChecksRewriteContent(t *testing.T) {
	const oldBody = "[root](../Root.md)\n"
	const oldLink = "[A](/old/A.md)\n"
	const newLink = "[A](/new/deeper/A.md)\n"
	const from = "old/A.md"
	const to = "new/deeper/A.md"
	readFailure := errors.New("read failed")

	for _, tc := range []struct {
		name         string
		edit         string
		reads        []string
		earlierWrite string
		alreadyMoved bool
		touchOnly    bool
		readErr      error
	}{
		{name: "write-overwrites", edit: "Ref.md", reads: []string{"Ref.md"}},
		{name: "partial-external", edit: "Second.md", reads: []string{"Ref.md", "Second.md"}, earlierWrite: "Ref.md"},
		{name: "partial-moved", edit: from, reads: []string{"Ref.md", from}, earlierWrite: "Ref.md"},
		{name: "partial-reread-fails", edit: "Second.md", reads: []string{"Ref.md", "Second.md"}, earlierWrite: "Ref.md", readErr: readFailure},
		{name: "already-moved", edit: to, reads: []string{to}, alreadyMoved: true},
		{name: "mtime-only", edit: from, reads: []string{"Ref.md", from}, touchOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "Root.md", "Root\n")
			buildTestWrite(t, vault, from, oldBody)
			if !tc.alreadyMoved {
				buildTestWrite(t, vault, "Ref.md", oldLink)
			}
			if tc.edit == "Second.md" {
				buildTestWrite(t, vault, "Second.md", oldLink)
			}
			if _, err := buildStrict(vault); err != nil {
				t.Fatal(err)
			}
			if tc.alreadyMoved {
				destination := filepath.Join(vault, to)
				if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(vault, from), destination); err != nil {
					t.Fatal(err)
				}
			}
			index := dbPath(vault)
			indexBefore := mustReadFile(t, index)
			var reads []string
			var editedBody string
			beforeRewriteRead(t, func(fullPath string) error {
				path, err := filepath.Rel(vault, fullPath)
				if err != nil {
					return err
				}
				path = filepath.ToSlash(path)
				reads = append(reads, path)
				if path != tc.edit {
					return nil
				}
				if tc.earlierWrite != "" && readVaultFile(t, vault, tc.earlierWrite) != newLink {
					t.Fatal("previous source was not written before checking the next")
				}
				body := readVaultFile(t, vault, tc.edit)
				if tc.readErr != nil {
					editedBody = body
					return tc.readErr
				}
				if tc.touchOnly {
					touch := time.Now().Add(2 * time.Second)
					return os.Chtimes(fullPath, touch, touch)
				}
				info, err := os.Stat(fullPath)
				if err != nil {
					return err
				}
				editedBody = body + "\nExternal paragraph.\n"
				if tc.earlierWrite != "" {
					editedBody = strings.NewReplacer("[A]", "[a]", "[root]", "[Root]").Replace(body)
				}
				if err := os.WriteFile(fullPath, []byte(editedBody), info.Mode().Perm()); err != nil {
					return err
				}
				return os.Chtimes(fullPath, info.ModTime(), info.ModTime())
			})

			_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new/deeper"})
			if !slices.Equal(reads, tc.reads) {
				t.Fatalf("reread paths = %v, want %v", reads, tc.reads)
			}
			if tc.touchOnly {
				if err != nil || readVaultFile(t, vault, to) != "[root](../../Root.md)\n" ||
					readVaultFile(t, vault, "Ref.md") != newLink {
					t.Fatalf("expected a move and link rewrites after touching mtime: %v", err)
				}
				assertPathAbsent(t, index+mutationRecordSuffix)
				return
			}

			conflictPath := filepath.Join(vault, tc.edit)
			wantError := "file changed before rewrite: " + conflictPath
			if tc.readErr != nil {
				wantError = "could not reread file before rewrite: " + conflictPath + ": " + tc.readErr.Error()
				if !errors.Is(err, tc.readErr) {
					t.Fatalf("reread error cause = %v, want %v", err, tc.readErr)
				}
			}
			if err == nil || err.Error() != wantError {
				t.Fatalf("expected a content conflict for %s, got %v", tc.edit, err)
			}
			if got := readVaultFile(t, vault, tc.edit); got != editedBody {
				t.Fatalf("external content = %q, want %q", got, editedBody)
			}
			if !bytes.Equal(indexBefore, mustReadFile(t, index)) {
				t.Fatal("conflict changed the index")
			}
			if !tc.alreadyMoved {
				assertPathAbsent(t, filepath.Join(vault, to))
			}
			if !tc.alreadyMoved && tc.edit != from {
				if got := readVaultFile(t, vault, from); got != oldBody {
					t.Fatalf("move source = %q, want %q", got, oldBody)
				}
			}
			if tc.earlierWrite != "" {
				if got := readVaultFile(t, vault, tc.earlierWrite); got != oldLink {
					t.Fatalf("earlier rewrite = %q, want original %q", got, oldLink)
				}
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
			if _, err := runMutationWithoutOracle(t, "The rollback leaves the injected external edit stale by design.", func() (*UpdateResult, error) { return Update(vault, UpdateOptions{Files: []string{"Root.md"}}) }); err != nil {
				t.Fatalf("forward conflict blocked the next mutation: %v", err)
			}
		})
	}
}

func TestMoveStopsRollbackAfterForwardConflict(t *testing.T) {
	const original = "[A](/old/A.md)\n"
	const candidate = "[A](/new/A.md)\n"
	const from, to = "old/A.md", "new/A.md"
	const forwardEdit = original + "External edit at the next write.\n"
	const rollbackEdit = candidate + "External edit before restoration.\n"

	vault := t.TempDir()
	buildTestWrite(t, vault, from, "A\n")
	for _, path := range []string{"First.md", "Second.md", "Third.md", "Z.md"} {
		buildTestWrite(t, vault, path, original)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	indexBefore := mustReadFile(t, index)
	beforeRewriteRead(t, func(fullPath string) error {
		if fullPath != filepath.Join(vault, "Z.md") {
			return nil
		}
		for _, path := range []string{"First.md", "Second.md", "Third.md"} {
			if got := readVaultFile(t, vault, path); got != candidate {
				t.Fatalf("%s before forward conflict = %q, want %q", path, got, candidate)
			}
		}
		return os.WriteFile(fullPath, []byte(forwardEdit), 0o644)
	})
	write := mutation.TestHooks.Restore
	t.Cleanup(func() { mutation.TestHooks.Restore = write })
	mutation.TestHooks.Restore = func(diskPath disk.Path, content []byte, mode os.FileMode) error {
		path := string(diskPath)
		if path == filepath.Join(vault, "Third.md") {
			buildTestWrite(t, vault, "Second.md", rollbackEdit)
		}
		return write(diskPath, content, mode)
	}

	_, err := runMutationMove(t, vault, MoveOptions{From: from, To: to})
	var forwardConflict *mutation.ForwardRewriteConflict
	var rollbackError *mutation.FailedMutationRollback
	if !errors.As(err, &forwardConflict) || !errors.As(err, &rollbackError) ||
		!strings.Contains(err.Error(), "file changed before rewrite: "+filepath.Join(vault, "Z.md")) ||
		!strings.Contains(err.Error(), "could not restore Second.md: file changed before rollback") ||
		!strings.Contains(err.Error(), "mdhop build") {
		t.Fatalf("expected forward and rollback conflicts with recovery guidance, got %v", err)
	}
	for path, want := range map[string]string{
		"First.md": candidate, "Second.md": rollbackEdit, "Third.md": original, "Z.md": forwardEdit, from: "A\n",
	} {
		if got := readVaultFile(t, vault, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	assertPathAbsent(t, filepath.Join(vault, to))
	recordBefore := mustReadFile(t, index+mutationRecordSuffix)
	var interrupted *InterruptedMutation
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{from}}); !errors.As(err, &interrupted) || interrupted.Op != "move" {
		t.Fatalf("next mutation = %v, want interruption notice", err)
	}
	if !bytes.Equal(indexBefore, mustReadFile(t, index)) ||
		!bytes.Equal(recordBefore, mustReadFile(t, index+mutationRecordSuffix)) {
		t.Fatal("forward conflict and rejected mutation must preserve the index and the interrupted mutation record")
	}
}

func TestSetChecksRewriteContent(t *testing.T) {
	const path = "Note.md"
	const original = "Original paragraph.\n"
	const edited = "An edited paragraph.\n"
	readFailure := errors.New("read failed")

	for _, tc := range []struct {
		name    string
		newBody string
		readErr error
	}{
		{name: "external-edit", newBody: edited},
		{name: "reread-fails", newBody: original, readErr: readFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, path, original)
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			indexBefore := mustReadFile(t, index)
			target, err := filepath.EvalSymlinks(filepath.Join(vault, path))
			if err != nil {
				t.Fatal(err)
			}
			beforeRewriteRead(t, func(fullPath string) error {
				if fullPath != target {
					t.Fatalf("unexpected reread path %q", fullPath)
				}
				if tc.readErr != nil {
					return tc.readErr
				}
				return os.WriteFile(fullPath, []byte(tc.newBody), 0o644)
			})

			_, err = runMutationSet(t, vault, SetOptions{File: path, Key: "status", Value: SetScalar("done")})
			if err == nil || !strings.Contains(err.Error(), path) ||
				(tc.readErr != nil && !errors.Is(err, tc.readErr)) ||
				(tc.readErr == nil && !strings.Contains(err.Error(), "file changed before rewrite")) {
				t.Fatalf("expected conflict or reread error for %s, got %v", path, err)
			}
			if body := readVaultFile(t, vault, path); body != tc.newBody {
				t.Fatalf("file = %q, want %q", body, tc.newBody)
			}
			if !bytes.Equal(indexBefore, mustReadFile(t, index)) {
				t.Fatal("failed set changed the index")
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
		})
	}
}

func beforeRewriteRead(t *testing.T, before func(string) error) {
	t.Helper()
	read := mutation.TestHooks.Read
	t.Cleanup(func() { mutation.TestHooks.Read = read })
	mutation.TestHooks.Read = func(path disk.Path) ([]byte, os.FileInfo, error) {
		if err := before(string(path)); err != nil {
			return nil, nil, err
		}
		return read(path)
	}
}

func TestMoveChecksAliasRewriteContent(t *testing.T) {
	const from, to = "old/A.md", "new/A.md"
	const original = "[A](/old/A.md)\n"
	const candidate = "[A](/new/A.md)\n"

	for _, link := range []struct {
		name string
		make func(string, string) error
	}{
		{name: "symlink", make: os.Symlink},
		{name: "hardlink", make: os.Link},
	} {
		t.Run(link.name, func(t *testing.T) {
			for _, tc := range []struct {
				name            string
				moved           bool
				externalContent string
				replaceAlias    bool
				rejectRename    bool
			}{
				{name: "external-sources"},
				{name: "external-to-moved", moved: true},
				{name: "external-save", externalContent: candidate + "External edit.\n"},
				{name: "external-save-to-original", externalContent: original},
				{name: "external-save-on-moved", moved: true, externalContent: candidate + "External edit.\n"},
				{name: "replaced-alias", externalContent: candidate, replaceAlias: true},
				{name: "rename-failure", moved: true, rejectRename: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					vault := t.TempDir()
					buildTestWrite(t, vault, "Ref.md", original)
					ref := filepath.Join(vault, "Ref.md")
					alias := "Second.md"
					if tc.moved {
						alias = from
						if err := os.MkdirAll(filepath.Join(vault, "old"), 0o755); err != nil {
							t.Fatal(err)
						}
					} else {
						buildTestWrite(t, vault, from, "A\n")
					}
					if err := link.make(ref, filepath.Join(vault, alias)); err != nil {
						t.Fatal(err)
					}
					if _, err := buildStrict(vault); err != nil {
						t.Fatal(err)
					}
					index := dbPath(vault)
					before := mustReadFile(t, index)
					renameError := errors.New("rename failed")
					if tc.rejectRename {
						rename := mutation.TestHooks.Rename
						mutation.TestHooks.Rename = func(_, _ disk.Path) error { return renameError }
						t.Cleanup(func() { mutation.TestHooks.Rename = rename })
					}

					beforeRewriteRead(t, func(fullPath string) error {
						if tc.externalContent == "" || fullPath != filepath.Join(vault, alias) {
							return nil
						}
						if got := readVaultFile(t, vault, "Ref.md"); got != candidate {
							t.Fatalf("first alias = %q before external save", got)
						}
						if tc.replaceAlias {
							// Atomically replace this path with a different file that
							// has the same bytes as the earlier rewrite.
							replacement := filepath.Join(vault, "Replacement")
							if err := os.WriteFile(replacement, []byte(tc.externalContent), 0o644); err != nil {
								return err
							}
							return os.Rename(replacement, fullPath)
						}
						return os.WriteFile(fullPath, []byte(tc.externalContent), 0o644)
					})

					result, err := runMutationWithoutOracle(t, "Injected writes deliberately modify a shared source during rollback and keep its old signature.", func() (*MoveResult, error) { return Move(vault, MoveOptions{From: from, To: to}) })
					if tc.rejectRename {
						if !errors.Is(err, renameError) {
							t.Fatalf("expected a rename error, got %v", err)
						}
						if readVaultFile(t, vault, "Ref.md") != original || readVaultFile(t, vault, alias) != original {
							t.Fatal("rename failure did not restore the alias body")
						}
						if !bytes.Equal(before, mustReadFile(t, index)) {
							t.Fatal("rename failure changed the index")
						}
						assertPathAbsent(t, index+mutationRecordSuffix)
						assertPathAbsent(t, filepath.Join(vault, to))
						return
					}
					if tc.externalContent != "" {
						if err == nil || !strings.Contains(err.Error(), "file changed before rewrite") ||
							!strings.Contains(err.Error(), filepath.FromSlash(alias)) {
							t.Fatalf("expected an external-edit conflict on %s, got %v", alias, err)
						}
						if got := readVaultFile(t, vault, alias); got != tc.externalContent {
							t.Fatalf("external content = %q, want %q", got, tc.externalContent)
						}
						if !bytes.Equal(before, mustReadFile(t, index)) {
							t.Fatal("alias conflict changed the index")
						}
						var rollbackError *mutation.FailedMutationRollback
						if tc.replaceAlias || tc.externalContent == original {
							if errors.As(err, &rollbackError) || readVaultFile(t, vault, "Ref.md") != original {
								t.Fatalf("expected original source body and successful rollback, got %v", err)
							}
							assertPathAbsent(t, index+mutationRecordSuffix)
						} else {
							if !errors.As(err, &rollbackError) || readVaultFile(t, vault, "Ref.md") != tc.externalContent {
								t.Fatalf("expected the external source body to stop rollback, got %v", err)
							}
							requireMutationRecord(t, index)
						}
						assertPathAbsent(t, filepath.Join(vault, to))
						return
					}

					if err != nil || len(result.Rewritten) != 2 {
						t.Fatalf("expected both alias rewrites and the move, got %+v, %v", result, err)
					}
					assertPathAbsent(t, filepath.Join(vault, from))
					assertPathAbsent(t, index+mutationRecordSuffix)
					if tc.moved {
						alias = to
					}
					for _, path := range []string{"Ref.md", alias} {
						if got := readVaultFile(t, vault, path); got != candidate {
							t.Fatalf("%s = %q, want %q", path, got, candidate)
						}
						edges := queryEdges(t, index, path)
						if len(edges) != 1 || edges[0].targetKey != vaultpath.Normalize(to).NoteKey().String() {
							t.Fatalf("rewritten edges for %s = %+v", path, edges)
						}
					}
				})
			}
		})
	}
}

func TestRewriteRejectsDifferentAliasPreparationSnapshots(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "First.md", "[[Old]]\n")
	first := filepath.Join(vault, "First.md")
	if err := os.Link(first, filepath.Join(vault, "Second.md")); err != nil {
		t.Fatal(err)
	}
	entry := rewriteEntry{sourcePath: vaultpath.Normalize("Second.md"), rawLink: "[[Old]]", newRawLink: "[[New]]", linkType: linkmodel.Wikilink, lineStart: 1}
	earlier := mustPrepareFileRewrites(t, vault, []rewriteEntry{entry})

	buildTestWrite(t, vault, "First.md", "[[Old]]\nExternal paragraph.\n")
	entry.sourcePath = vaultpath.Normalize("First.md")
	later := mustPrepareFileRewrites(t, vault, []rewriteEntry{entry})

	if _, _, failures, err := applyPreparedFileRewrites(append(later, earlier...)); err == nil ||
		!strings.Contains(err.Error(), "file changed before rewrite") || !strings.Contains(err.Error(), "Second.md") || len(failures) != 0 {
		t.Fatalf("expected stale alias candidate to cause a conflict and roll back, got %v, rollback failures: %v", err, failures)
	}
	if got := readVaultFile(t, vault, "Second.md"); got != "[[Old]]\nExternal paragraph.\n" {
		t.Fatalf("stale alias candidate overwrote newer content: %q", got)
	}
}

func TestRewriteRollbackAcrossDistinctAliasCandidates(t *testing.T) {
	vault := t.TempDir()
	const original = "[[Old]]\n"
	buildTestWrite(t, vault, "First.md", original)
	if err := os.Link(filepath.Join(vault, "First.md"), filepath.Join(vault, "Second.md")); err != nil {
		t.Fatal(err)
	}
	rewrites := []rewriteEntry{
		{sourcePath: vaultpath.Normalize("First.md"), rawLink: "[[Old]]", newRawLink: "[[One]]", linkType: linkmodel.Wikilink, lineStart: 1},
		{sourcePath: vaultpath.Normalize("Second.md"), rawLink: "[[Old]]", newRawLink: "[[Two]]", linkType: linkmodel.Wikilink, lineStart: 1},
	}
	_, backups, failures, err := applyPreparedFileRewrites(mustPrepareFileRewrites(t, vault, rewrites))
	if err != nil || len(failures) > 0 {
		t.Fatalf("rewrite error = %v, rollback failures = %v", err, failures)
	}
	if got := readVaultFile(t, vault, "First.md"); got != "[[Two]]\n" {
		t.Fatalf("body after both writes = %q", got)
	}
	if failures := mutation.RestoreBackupFiles(diskPathFromOS(vault), backups); len(failures) > 0 {
		t.Fatalf("rollback failures = %v", failures)
	}
	for _, path := range []string{"First.md", "Second.md"} {
		if got := readVaultFile(t, vault, path); got != original {
			t.Fatalf("%s after rollback = %q, want %q", path, got, original)
		}
	}
}
