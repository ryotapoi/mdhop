package core

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestDeleteNoDB(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"A.md"}})
	if err == nil || !strings.Contains(err.Error(), "index not found") {
		t.Errorf("expected index not found error, got: %v", err)
	}
}

func TestDeleteAndUpdateMissingBatchOrder(t *testing.T) {
	operations := []struct {
		name string
		run  func(string, []string) ([]string, []string, error)
	}{
		{"delete", func(vault string, files []string) ([]string, []string, error) {
			result, err := runMutationDelete(t, vault, DeleteOptions{Files: files})
			if err != nil {
				return nil, nil, err
			}
			return result.Deleted, result.Phantomed, nil
		}},
		{"update", func(vault string, files []string) ([]string, []string, error) {
			result, err := runMutationUpdate(t, vault, UpdateOptions{Files: files})
			if err != nil {
				return nil, nil, err
			}
			return result.Deleted, result.Phantomed, nil
		}},
	}
	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			for _, files := range [][]string{{"A.md", "B.md"}, {"B.md", "A.md"}} {
				t.Run(strings.Join(files, ","), func(t *testing.T) {
					vault := t.TempDir()
					for path, body := range map[string]string{"A.md": "[[B]]\n", "B.md": "# B\n"} {
						if err := os.WriteFile(filepath.Join(vault, path), []byte(body), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := Build(vault); err != nil {
						t.Fatalf("build: %v", err)
					}
					for _, path := range files {
						if err := os.Remove(filepath.Join(vault, path)); err != nil {
							t.Fatal(err)
						}
					}

					deleted, phantomed, err := operation.run(vault, files)
					if err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(deleted, []string{"A.md", "B.md"}) || len(phantomed) != 0 {
						t.Errorf("deleted=%v, phantomed=%v, want deleted=[A.md B.md], phantomed=[]", deleted, phantomed)
					}
					for _, nodeType := range []linkmodel.NodeType{linkmodel.NodeTypeNote, linkmodel.NodeTypePhantom} {
						if nodes := queryNodes(t, dbPath(vault), nodeType); len(nodes) != 0 {
							t.Errorf("remaining %s nodes: %+v", nodeType, nodes)
						}
					}
				})
			}
		})
	}
}

func TestDeleteUnreferencedFile(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Remove from disk first (delete reflects file removal).
	if err := os.Remove(filepath.Join(vault, "C.md")); err != nil {
		t.Fatalf("remove C.md: %v", err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"C.md"}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	if len(result.Deleted) != 1 || result.Deleted[0] != "C.md" {
		t.Errorf("Deleted = %v, want [C.md]", result.Deleted)
	}
	if len(result.Phantomed) != 0 {
		t.Errorf("Phantomed = %v, want []", result.Phantomed)
	}

	notes := queryNodes(t, dbPath(vault), "note")
	for _, n := range notes {
		if n.path == "C.md" {
			t.Error("C.md note should have been deleted")
		}
	}
}

func TestDeleteReferencedFileBecomesPhantom(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove B.md: %v", err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	if len(result.Phantomed) != 1 || result.Phantomed[0] != "B.md" {
		t.Errorf("Phantomed = %v, want [B.md]", result.Phantomed)
	}
	if len(result.Deleted) != 0 {
		t.Errorf("Deleted = %v, want []", result.Deleted)
	}

	phantoms := queryNodes(t, dbPath(vault), "phantom")
	var foundB bool
	for _, p := range phantoms {
		if p.name == "B" {
			foundB = true
			if p.existsFlag != 0 {
				t.Errorf("phantom B should have exists_flag=0")
			}
			if p.path != "" {
				t.Errorf("phantom B should have empty path, got %s", p.path)
			}
		}
	}
	if !foundB {
		t.Error("phantom B not found after delete")
	}

	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var bNodeID int64
	err = db.QueryRow("SELECT id FROM nodes WHERE type='phantom' AND name='B'").Scan(&bNodeID)
	if err != nil {
		t.Fatalf("query phantom B: %v", err)
	}
	var outCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM edges WHERE source_id = ?", bNodeID).Scan(&outCount); err != nil {
		t.Fatalf("count outgoing: %v", err)
	}
	if outCount != 0 {
		t.Errorf("phantom B should have 0 outgoing edges, got %d", outCount)
	}

	var bLines sql.NullInt64
	if err := db.QueryRow("SELECT lines FROM nodes WHERE id = ?", bNodeID).Scan(&bLines); err != nil {
		t.Fatalf("query phantom B lines: %v", err)
	}
	if bLines.Valid {
		t.Errorf("phantom B lines should be NULL, got %d", bLines.Int64)
	}

	var inCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM edges WHERE target_id = ?", bNodeID).Scan(&inCount); err != nil {
		t.Fatalf("count incoming: %v", err)
	}
	if inCount != 1 {
		t.Errorf("phantom B should have 1 incoming edge (from A), got %d", inCount)
	}
}

func TestDeleteOrphanTagCleanup(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	tagsBefore := queryNodes(t, dbPath(vault), "tag")
	var hasOnlyB bool
	for _, tag := range tagsBefore {
		if tag.name == "#only_b" {
			hasOnlyB = true
		}
	}
	if !hasOnlyB {
		t.Fatal("#only_b tag should exist before delete")
	}

	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove B.md: %v", err)
	}

	if _, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	tagsAfter := queryNodes(t, dbPath(vault), "tag")
	for _, tag := range tagsAfter {
		if tag.name == "#only_b" {
			t.Error("#only_b tag should have been cleaned up as orphan")
		}
	}

	var hasShared bool
	for _, tag := range tagsAfter {
		if tag.name == "#shared" {
			hasShared = true
		}
	}
	if !hasShared {
		t.Error("#shared tag should still exist (A references it)")
	}
}

func TestDeletePartialErrorNoChanges(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	beforeNotes := countNotes(t, dbPath(vault))
	beforeEdges := countEdges(t, dbPath(vault))

	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"C.md", "NotExist.md"}})
	if err == nil || !strings.Contains(err.Error(), "file not registered") {
		t.Errorf("expected file not registered error, got: %v", err)
	}

	// DB should be unchanged — validation happens before any mutations.
	afterNotes := countNotes(t, dbPath(vault))
	afterEdges := countEdges(t, dbPath(vault))
	if beforeNotes != afterNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, afterNotes)
	}
	if beforeEdges != afterEdges {
		t.Errorf("edges changed: %d → %d", beforeEdges, afterEdges)
	}
}

func TestDeleteExistingPhantomEdgeReassignment(t *testing.T) {
	// Tests the edge reassignment path where a phantom with the same name
	// already exists when deleting a note.
	vault := copyVault(t, "vault_delete")
	// Give B frontmatter so the reassignment path must also drop the note's meta.
	writeVaultFile(t, vault, "B.md", "---\ntitle: BTitle\n---\n[[A]]\n#shared\n#only_b\n")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if meta := queryMetaForPath(t, dbPath(vault), "B.md"); len(meta) != 1 {
		t.Fatalf("expected 1 meta row for B.md before delete, got %d", len(meta))
	}

	// Manually insert a phantom "B" into the DB to simulate pre-existing phantom.
	db := openTestDB(t, dbPath(vault))
	phantomKey := "phantom:name:b"
	_, err := db.Exec(
		"INSERT INTO nodes (node_key, type, name, path, exists_flag) VALUES (?, 'phantom', 'B', NULL, 0)",
		phantomKey,
	)
	if err != nil {
		db.Close()
		t.Fatalf("insert phantom: %v", err)
	}
	var existingPhantomID int64
	if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", phantomKey).Scan(&existingPhantomID); err != nil {
		db.Close()
		t.Fatalf("query phantom id: %v", err)
	}
	var removedNoteID int64
	if err := db.QueryRow("SELECT id FROM nodes WHERE type = 'note' AND path = 'B.md'").Scan(&removedNoteID); err != nil {
		db.Close()
		t.Fatalf("query B note id: %v", err)
	}
	db.Close()

	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove B.md: %v", err)
	}

	// Delete B.md — A references B, so it should reassign edges to existing phantom.
	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Phantomed) != 1 || result.Phantomed[0] != "B.md" {
		t.Errorf("Phantomed = %v, want [B.md]", result.Phantomed)
	}
	if len(result.Deleted) != 0 {
		t.Errorf("Deleted = %v, want []", result.Deleted)
	}

	db2 := openTestDB(t, dbPath(vault))
	defer db2.Close()
	var noteCount int
	if err := db2.QueryRow("SELECT COUNT(*) FROM nodes WHERE type='note' AND name='B'").Scan(&noteCount); err != nil {
		t.Fatalf("count notes: %v", err)
	}
	if noteCount != 0 {
		t.Error("note B should have been deleted (edges reassigned to existing phantom)")
	}

	var inCount int
	if err := db2.QueryRow("SELECT COUNT(*) FROM edges WHERE target_id = ?", existingPhantomID).Scan(&inCount); err != nil {
		t.Fatalf("count incoming: %v", err)
	}
	if inCount != 1 {
		t.Errorf("existing phantom should have 1 incoming edge (from A), got %d", inCount)
	}
	var reassignedEdgeCount int
	if err := db2.QueryRow(`
		SELECT COUNT(*)
		FROM edges e
		JOIN nodes source ON source.id = e.source_id
		WHERE e.target_id = ? AND source.path = 'A.md' AND e.raw_link = '[[B]]' AND e.link_type = 'wikilink'
	`, existingPhantomID).Scan(&reassignedEdgeCount); err != nil {
		t.Fatalf("query reassigned edge: %v", err)
	}
	if reassignedEdgeCount != 1 {
		t.Errorf("expected A.md [[B]] wikilink to be reassigned to existing phantom, got %d", reassignedEdgeCount)
	}

	var oldNodeEdges int
	if err := db2.QueryRow("SELECT COUNT(*) FROM edges WHERE source_id = ? OR target_id = ?", removedNoteID, removedNoteID).Scan(&oldNodeEdges); err != nil {
		t.Fatalf("count edges for removed note: %v", err)
	}
	if oldNodeEdges != 0 {
		t.Errorf("removed note ID %d still has %d edges", removedNoteID, oldNodeEdges)
	}

	var phantomCount int
	if err := db2.QueryRow("SELECT COUNT(*) FROM nodes WHERE type='phantom' AND node_key = ?", phantomKey).Scan(&phantomCount); err != nil {
		t.Fatalf("count phantoms: %v", err)
	}
	if phantomCount != 1 {
		t.Errorf("expected exactly 1 phantom B, got %d", phantomCount)
	}

	if c := countMeta(t, dbPath(vault)); c != 0 {
		t.Errorf("expected 0 meta rows after delete with existing phantom, got %d", c)
	}
}

func TestDeleteDuplicateFileArgs(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.Remove(filepath.Join(vault, "C.md")); err != nil {
		t.Fatalf("remove C.md: %v", err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"C.md", "C.md"}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "C.md" {
		t.Errorf("Deleted = %v, want [C.md]", result.Deleted)
	}
}

func TestDeleteRemoveFiles_AlreadyRemoved(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	os.Remove(filepath.Join(vault, "C.md"))

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"C.md"}, RemoveFiles: true})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "C.md" {
		t.Errorf("Deleted = %v, want [C.md]", result.Deleted)
	}
}

func TestDeleteRemoveFiles_Phantomize(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}, RemoveFiles: true})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Phantomed) != 1 || result.Phantomed[0] != "B.md" {
		t.Errorf("Phantomed = %v, want [B.md]", result.Phantomed)
	}

	if _, err := os.Stat(filepath.Join(vault, "B.md")); !os.IsNotExist(err) {
		t.Error("B.md should not exist on disk after RemoveFiles")
	}
}

func TestDeleteRemoveFiles_VaultEscape(t *testing.T) {
	vault := copyVault(t, "vault_delete")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Inject a malicious path directly into the DB.
	db, err := openSQLiteFixture(indexfs.FromLocation(disk.Path(dbPath(vault))))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	_, err = db.Exec(
		`INSERT INTO nodes (node_key, type, name, path, exists_flag, mtime_ns, size) VALUES (?, 'note', 'evil', ?, 1, 0, 0)`,
		vaultpath.Normalize("../evil.md").NoteKey().String(), "../evil.md")
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	db.Close()

	// Create the file outside vault so os.Remove would succeed without protection.
	evilPath := filepath.Join(vault, "..", "evil.md")
	if err := os.WriteFile(evilPath, []byte("evil"), 0o644); err != nil {
		t.Fatalf("write evil.md: %v", err)
	}
	defer os.Remove(evilPath)

	_, err = runMutationDelete(t, vault, DeleteOptions{Files: []string{"../evil.md"}, RemoveFiles: true})
	if err == nil || !strings.Contains(err.Error(), "path escapes vault") {
		t.Errorf("expected 'path escapes vault' error, got: %v", err)
	}

	if _, err := os.Stat(evilPath); err != nil {
		t.Error("evil.md outside vault should not be deleted")
	}
}

func TestDelete_DirExpansion(t *testing.T) {
	// Test that _ and % in directory names are properly escaped for LIKE.
	vault := t.TempDir()
	for dir, name := range map[string]string{"dir_100%": "A.md", "dirX100Y": "B.md"} {
		if err := os.MkdirAll(filepath.Join(vault, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(vault, dir, name), []byte("content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"dir_100%"}, RemoveFiles: true})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "dir_100%/A.md" {
		t.Errorf("Deleted = %v, want [dir_100%%/A.md]", result.Deleted)
	}
	if _, err := os.Stat(filepath.Join(vault, "dirX100Y", "B.md")); err != nil {
		t.Errorf("similar directory should remain untouched: %v", err)
	}
}

func TestDelete_DirRm_ExpansionAndCleanup(t *testing.T) {
	vault := copyVault(t, "vault_delete_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	lateAsset := filepath.Join(vault, "sub", "late.bin")
	lateMarkdown := filepath.Join(vault, "sub", "late.md")
	hiddenAsset := filepath.Join(vault, "sub", ".hidden", "keep.bin")
	for path, content := range map[string]string{
		lateAsset:    "asset",
		lateMarkdown: "markdown",
		hiddenAsset:  "hidden",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"sub"}, RemoveFiles: true})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	// A and B are referenced by Root.md → phantomed.
	// inner/C.md is unreferenced → deleted.
	if len(result.Phantomed) != 2 {
		t.Errorf("Phantomed = %v, want 2 items", result.Phantomed)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "sub/inner/C.md" {
		t.Errorf("Deleted = %v, want [sub/inner/C.md]", result.Deleted)
	}

	for _, path := range []string{"sub/A.md", "sub/B.md", "sub/inner/C.md", "sub/late.bin"} {
		if _, err := os.Stat(filepath.Join(vault, path)); !os.IsNotExist(err) {
			t.Errorf("%s should be gone, got %v", path, err)
		}
	}
	for _, path := range []string{"sub/late.md", "sub/.hidden/keep.bin"} {
		if _, err := os.Stat(filepath.Join(vault, path)); err != nil {
			t.Errorf("%s should remain: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(vault, "sub", "inner")); !os.IsNotExist(err) {
		t.Errorf("empty nested directory should be removed, got %v", err)
	}
}

func TestDelete_DirRm_CleansParentsOfMissingDirectories(t *testing.T) {
	for _, tc := range []struct {
		name         string
		keepMarkdown bool
	}{
		{name: "empty selected directory"},
		{name: "unregistered Markdown", keepMarkdown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			note := "a/b/c/Note.md"
			writeVaultFile(t, vault, note, "# Note\n")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(vault, "a", "b")); err != nil {
				t.Fatal(err)
			}
			const markdown = "# Unregistered\n"
			if tc.keepMarkdown {
				writeVaultFile(t, vault, "a/Keep.md", markdown)
			}

			result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"a/"}, RemoveFiles: true})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(result.Deleted, []string{note}) || len(result.Phantomed) != 0 {
				t.Errorf("delete result = %+v, want only %s deleted", result, note)
			}
			stats, err := Stats(vault, StatsOptions{Fields: []string{"notes_total"}})
			if err != nil {
				t.Fatal(err)
			}
			if stats.NotesTotal != 0 {
				t.Errorf("notes_total = %d, want 0", stats.NotesTotal)
			}
			assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
			if tc.keepMarkdown {
				if got := mustReadFile(t, filepath.Join(vault, "a", "Keep.md")); string(got) != markdown {
					t.Errorf("unregistered Markdown = %q, want %q", got, markdown)
				}
			} else {
				assertPathAbsent(t, filepath.Join(vault, "a"))
			}
		})
	}
}

func TestDelete_DirRm_PreservesMarkdownSymlinkReplacingMissingParent(t *testing.T) {
	vault := t.TempDir()
	note := "a/Keep.md/c/Note.md"
	const protected = "# Protected\n"
	writeVaultFile(t, vault, note, "# Note\n")
	writeVaultFile(t, vault, "untouched/Keep.md", protected)
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(vault, "a", "Keep.md")
	target := filepath.Join(vault, "untouched")
	if err := os.RemoveAll(symlink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, symlink); err != nil {
		t.Fatal(err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"a/"}, RemoveFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Deleted, []string{note}) || len(result.Phantomed) != 0 {
		t.Errorf("delete result = %+v, want only %s deleted", result, note)
	}
	stats, err := Stats(vault, StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatal(err)
	}
	if stats.NotesTotal != 1 {
		t.Errorf("notes_total = %d, want 1", stats.NotesTotal)
	}
	assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
	if got, err := os.Readlink(symlink); err != nil || got != target {
		t.Errorf("symlink = (%q, %v), want %q", got, err, target)
	}
	if got := mustReadFile(t, filepath.Join(target, "Keep.md")); string(got) != protected {
		t.Errorf("protected Markdown = %q, want %q", got, protected)
	}
}

func TestDelete_DirRm_PreservesRecreatedRegisteredAsset(t *testing.T) {
	vault := t.TempDir()
	t.Chdir(filepath.Dir(vault))
	vault = filepath.Base(vault)
	asset := "Cafe\u0301/re\u0301sume\u0301.bin"
	registeredOnly := "Cafe\u0301/registered/image.bin"
	lateAsset := "Cafe\u0301/late/alias.bin"
	writeVaultFile(t, vault, asset, "original")
	writeVaultFile(t, vault, registeredOnly, "other registered asset")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	latePath := filepath.Join(vault, lateAsset)
	if err := os.Mkdir(filepath.Dir(latePath), 0o755); err != nil {
		t.Fatal(err)
	}
	assetPath := filepath.Join(vault, asset)
	if err := os.Link(assetPath, latePath); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	previousHook := ConcurrentIndexReplayPoint
	ConcurrentIndexReplayPoint = func(point string) {
		if point != "mutation-after-commit" {
			return
		}
		assertPathAbsent(t, assetPath)
		if got := mustReadFile(t, latePath); string(got) != "original" {
			t.Fatalf("unregistered hard link before cleanup = %q", got)
		}
		if got := queryNodes(t, index, linkmodel.NodeTypeAsset); len(got) != 0 {
			t.Fatalf("asset nodes after commit = %+v, want none", got)
		}
		record := requireMutationRecord(t, index)
		want := []string{"Café/late/alias.bin", "Café/registered/image.bin", "Café/résumé.bin"}
		if !slices.Equal(record.Files, want) {
			t.Fatalf("delete record files = %q, want %q", record.Files, want)
		}
		writeVaultFile(t, vault, asset, "recreated")
	}
	t.Cleanup(func() { ConcurrentIndexReplayPoint = previousHook })

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"Café/"}, RemoveFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Café/registered/image.bin", "Café/résumé.bin"}; !slices.Equal(result.Deleted, want) {
		t.Errorf("deleted = %q, want %q", result.Deleted, want)
	}
	if got := mustReadFile(t, assetPath); string(got) != "recreated" {
		t.Errorf("recreated asset = %q", got)
	}
	assertPathAbsent(t, filepath.Join(vault, "Cafe\u0301/late"))
	assertPathAbsent(t, filepath.Join(vault, "Cafe\u0301/registered"))
	assertPathAbsent(t, index+mutationRecordSuffix)
}

func TestDelete_DirRm_CleansOnlySelectedDirectories(t *testing.T) {
	for _, tc := range []struct {
		name       string
		registered []string
		lateAssets []string
		args       []string
		removed    []string
		kept       []string
	}{
		{
			name:       "late asset in nested directory",
			registered: []string{"sub/A.md"},
			lateAssets: []string{"sub/extra/image.png"},
			args:       []string{"sub/"},
			removed:    []string{"sub"},
		},
		{
			name:       "parent outside selection",
			registered: []string{"parent/sub/A.md"},
			lateAssets: []string{"parent/sub/extra/image.png"},
			args:       []string{"parent/sub/"},
			removed:    []string{"parent/sub"},
			kept:       []string{"parent"},
		},
		{
			name:       "multiple directories and single file",
			registered: []string{"parent/sub/A.md", "second/B.md", "parent/sub-other/Single.md"},
			lateAssets: []string{"second/extra/image.png"},
			args:       []string{"parent/sub/", "second/", "parent/sub-other/Single.md"},
			removed:    []string{"parent/sub", "second", "parent/sub-other/Single.md"},
			kept:       []string{"parent", "parent/sub-other"},
		},
		{
			name:       "overlapping directories",
			registered: []string{"parent/sub/A.md"},
			lateAssets: []string{"parent/sub/extra/image.png"},
			args:       []string{"parent/sub/", "parent/"},
			removed:    []string{"parent"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			for _, path := range tc.registered {
				writeVaultFile(t, vault, path, "# Note\n")
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			for _, path := range tc.lateAssets {
				writeVaultFile(t, vault, path, "asset")
			}
			if err := os.Mkdir(filepath.Join(vault, "outside"), 0o755); err != nil {
				t.Fatal(err)
			}

			if _, err := runMutationDelete(t, vault, DeleteOptions{Files: tc.args, RemoveFiles: true}); err != nil {
				t.Fatal(err)
			}
			for _, path := range tc.removed {
				if _, err := os.Lstat(filepath.Join(vault, path)); !os.IsNotExist(err) {
					t.Errorf("%s should be removed: %v", path, err)
				}
			}
			for _, path := range append([]string{"outside"}, tc.kept...) {
				if info, err := os.Stat(filepath.Join(vault, path)); err != nil || !info.IsDir() {
					t.Errorf("directory %s should remain: %v", path, err)
				}
			}
		})
	}
}

func TestDelete_DirRm_RejectsLateAssetOutsideVault(t *testing.T) {
	vault := t.TempDir()
	link := filepath.Join(vault, "link")
	writeVaultFile(t, vault, "link/selected/missing/A.md", "# Note\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(link); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	asset := "selected/extra/image.png"
	writeVaultFile(t, outside, asset, "keep")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"link/selected/"}, RemoveFiles: true})
	if err == nil || !strings.Contains(err.Error(), "path escapes vault: link/selected/extra/image.png") {
		t.Errorf("delete error = %v, want vault boundary error", err)
	}
	if got, err := os.ReadFile(filepath.Join(outside, asset)); err != nil || string(got) != "keep" {
		t.Errorf("external asset or its parent directories changed: %q, %v", got, err)
	}
	if got := countNotes(t, dbPath(vault)); got != 1 {
		t.Errorf("countNotes = %d, want 1", got)
	}
}

func TestDelete_DirNoRm(t *testing.T) {
	vault := copyVault(t, "vault_delete_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	for _, path := range []string{"sub/A.md", "sub/B.md", "sub/inner/C.md"} {
		if err := os.Remove(filepath.Join(vault, path)); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"sub/"}, RemoveFiles: false})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	if got := len(result.Phantomed) + len(result.Deleted); got != 3 {
		t.Errorf("processed %d paths, want 3; Phantomed=%v Deleted=%v", got, result.Phantomed, result.Deleted)
	}
}

func TestDelete_DirRm_AssetCleanupErrorAfterDBUpdate(t *testing.T) {
	vault := copyVault(t, "vault_delete_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	asset := filepath.Join(vault, "sub", "late.bin")
	if err := os.WriteFile(asset, []byte("asset"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cleanupErr := errors.New("asset cleanup denied")
	originalRemove := mutation.TestHooks.RemoveAsset
	mutation.TestHooks.RemoveAsset = func(diskPath disk.Path) error {
		path := string(diskPath)
		if path == asset {
			record := requireMutationRecord(t, dbPath(vault))
			if record.Op != "delete" || !slices.Contains(record.Files, "sub/late.bin") || !slices.Contains(record.Files, "sub/A.md") {
				t.Fatalf("directory delete record = %+v", record)
			}
			return cleanupErr
		}
		return os.Remove(path)
	}
	t.Cleanup(func() { mutation.TestHooks.RemoveAsset = originalRemove })

	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"sub/"}, RemoveFiles: true})
	if !errors.Is(err, cleanupErr) {
		t.Fatalf("delete error = %v, want asset cleanup error", err)
	}
	for _, want := range []string{"post-delete cleanup failed", "registered files and database updates completed", asset} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("delete error = %q, missing %q", err, want)
		}
	}
	_ = requireMutationRecord(t, dbPath(vault))
	if _, err := os.Stat(filepath.Join(vault, "sub", "A.md")); !os.IsNotExist(err) {
		t.Errorf("registered file remains after cleanup error: %v", err)
	}
	result, err := Stats(vault, StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if result.NotesTotal != 1 {
		t.Errorf("notes_total = %d, want 1 after deleting sub notes", result.NotesTotal)
	}
}

func TestDelete_DirRm_AssetWalkErrorAfterDBUpdate(t *testing.T) {
	vault := copyVault(t, "vault_delete_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	walkPath := filepath.Join(vault, "sub", "late.bin")
	walkErr := errors.New("asset walk denied")
	originalWalk := deleteAssetWalk
	deleteAssetWalk = func(_ disk.Path, walkFn func(disk.Path, os.FileInfo, error) error) error {
		return walkFn(disk.Path(walkPath), nil, walkErr)
	}
	t.Cleanup(func() { deleteAssetWalk = originalWalk })

	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"sub/"}, RemoveFiles: true})
	if !errors.Is(err, walkErr) {
		t.Fatalf("delete error = %v, want asset walk error", err)
	}
	for _, want := range []string{"post-delete cleanup failed", "registered files and database updates completed", walkPath} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("delete error = %q, missing %q", err, want)
		}
	}
	result, statErr := Stats(vault, StatsOptions{Fields: []string{"notes_total"}})
	if statErr != nil {
		t.Fatalf("stats: %v", statErr)
	}
	if result.NotesTotal != 1 {
		t.Errorf("notes_total = %d, want 1 after deleting sub notes", result.NotesTotal)
	}
}

func TestDelete_DirRm_EmptyDirCleanupErrorAfterDBUpdate(t *testing.T) {
	vault := copyVault(t, "vault_delete_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	cleanupErr := errors.New("empty directory cleanup denied")
	originalCleanup := mutation.TestHooks.RemoveEmptyDirectories
	mutation.TestHooks.RemoveEmptyDirectories = func(_, _ disk.Path, _, _ []disk.Path) error { return cleanupErr }
	t.Cleanup(func() { mutation.TestHooks.RemoveEmptyDirectories = originalCleanup })

	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"sub/"}, RemoveFiles: true})
	if !errors.Is(err, cleanupErr) {
		t.Fatalf("delete error = %v, want empty directory cleanup error", err)
	}
	for _, want := range []string{"post-delete cleanup failed", "registered files and database updates completed", cleanupErr.Error()} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("delete error = %q, missing %q", err, want)
		}
	}
	result, statErr := Stats(vault, StatsOptions{Fields: []string{"notes_total"}})
	if statErr != nil {
		t.Fatalf("stats: %v", statErr)
	}
	if result.NotesTotal != 1 {
		t.Errorf("notes_total = %d, want 1 after deleting sub notes", result.NotesTotal)
	}
}

func cleanupTestVaultReal(t *testing.T, vault string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(vault)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestCleanupEmptyDirs_Basic(t *testing.T) {
	for _, parent := range []string{"a", "..archive"} {
		t.Run(parent, func(t *testing.T) {
			vault := t.TempDir()
			dir := filepath.Join(vault, parent, "b")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}

			if err := mutation.TestHooks.CleanupEmptyDirs(disk.Path(vault), disk.Path(cleanupTestVaultReal(t, vault)), testDiskPaths(filepath.Join(vault, parent)), testDiskPaths(filepath.Join(dir, "X.md"))); err != nil {
				t.Fatalf("cleanup: %v", err)
			}

			for _, path := range []string{dir, filepath.Join(vault, parent)} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("%s should be removed: %v", path, err)
				}
			}
			if _, err := os.Stat(vault); err != nil {
				t.Fatalf("vault root should remain: %v", err)
			}
		})
	}
}

func TestCleanupEmptyDirs_OutsideVault(t *testing.T) {
	for _, path := range []string{"../X.md", "../outside/X.md"} {
		t.Run(path, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			if err := os.Mkdir(vault, 0o755); err != nil {
				t.Fatal(err)
			}
			vaultReal := cleanupTestVaultReal(t, vault)
			outside := filepath.Dir(filepath.Join(vault, filepath.FromSlash(path)))
			if outside == root {
				// Leave the parent empty so its survival tests the boundary check.
				if err := os.Remove(vault); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(outside, 0o755); err != nil {
				t.Fatal(err)
			}

			file := filepath.Join(vault, filepath.FromSlash(path))
			if err := mutation.TestHooks.CleanupEmptyDirs(disk.Path(vault), disk.Path(vaultReal), testDiskPaths(outside), testDiskPaths(file)); err != nil {
				t.Fatalf("cleanup: %v", err)
			}
			if _, err := os.Stat(outside); err != nil {
				t.Fatalf("outside directory should remain: %v", err)
			}
		})
	}
}

func TestCleanupEmptyDirs_RejectsDirectoryWithExternalParent(t *testing.T) {
	vault := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(vault, "alias")
	if err := os.Symlink(outside, alias); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(alias, "sub", "X.md")
	err := mutation.TestHooks.CleanupEmptyDirs(disk.Path(vault), disk.Path(cleanupTestVaultReal(t, vault)), testDiskPaths(alias), testDiskPaths(file))
	if err == nil || !strings.Contains(err.Error(), "path escapes vault") {
		t.Errorf("cleanup error = %v, want vault boundary error", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "sub")); err != nil {
		t.Errorf("external directory should remain: %v", err)
	}
	if _, err := os.Lstat(alias); err != nil {
		t.Errorf("alias should remain: %v", err)
	}
}

func TestCleanupEmptyDirs_NonEmpty(t *testing.T) {
	vault := t.TempDir()
	dir := filepath.Join(vault, "a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "image.png"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := mutation.TestHooks.CleanupEmptyDirs(disk.Path(vault), disk.Path(cleanupTestVaultReal(t, vault)), testDiskPaths(dir), testDiskPaths(filepath.Join(dir, "X.md"))); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Error("a/ should NOT be removed (has image.png)")
	}
}

func TestCleanupEmptyDirs_UnexpectedError(t *testing.T) {
	vault := t.TempDir()
	blocked := filepath.Join(vault, "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := mutation.TestHooks.CleanupEmptyDirs(disk.Path(vault), disk.Path(cleanupTestVaultReal(t, vault)), testDiskPaths(blocked), testDiskPaths(filepath.Join(blocked, "child", "X.md")))
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("CleanupEmptyDirs error = %v, want ENOTDIR", err)
	}
	if !strings.Contains(err.Error(), filepath.Join(vault, "blocked", "child")) {
		t.Errorf("cleanup error should name failed path: %v", err)
	}
}

func TestCleanupEmptyDirs_MissingDirectory(t *testing.T) {
	vault := t.TempDir()
	dir := filepath.Join(vault, "gone")
	if err := mutation.TestHooks.CleanupEmptyDirs(disk.Path(vault), disk.Path(cleanupTestVaultReal(t, vault)), testDiskPaths(dir), testDiskPaths(filepath.Join(dir, "X.md"))); err != nil {
		t.Fatalf("CleanupEmptyDirs missing directory: %v", err)
	}
}

func TestDeleteMetaCleanup(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: Hello\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, dbPath(vault), "A.md")
	if len(meta) != 1 {
		t.Fatalf("expected 1 meta row before delete, got %d", len(meta))
	}

	os.Remove(filepath.Join(vault, "A.md"))
	if _, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if c := countMeta(t, dbPath(vault)); c != 0 {
		t.Errorf("expected 0 meta rows after delete, got %d", c)
	}
}

func TestDeletePhantomizedMetaCleanup(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("---\ntitle: BTitle\npriority: 42\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, dbPath(vault), "B.md")
	if len(meta) != 2 {
		t.Fatalf("expected 2 meta rows for B.md, got %d", len(meta))
	}

	os.Remove(filepath.Join(vault, "B.md"))
	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Phantomed) != 1 {
		t.Errorf("expected B.md to be phantomized")
	}

	if c := countMeta(t, dbPath(vault)); c != 0 {
		t.Errorf("expected 0 meta rows after phantom conversion, got %d", c)
	}
}

func TestDeleteSameNameAddThenDeleteAgain(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "A.md", "[[B]]\n")
	writeVaultFile(t, vault, "B.md", "first\n")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove first B.md: %v", err)
	}
	firstDelete, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("first delete: %v", err)
	}
	if len(firstDelete.Phantomed) != 1 {
		t.Fatalf("first delete should phantomize B.md, got: %+v", firstDelete)
	}

	writeVaultFile(t, vault, "B.md", "second\n")
	added, err := runMutationAdd(t, vault, AddOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("add second B.md: %v", err)
	}
	if len(added.Promoted) != 1 || added.Promoted[0] != "B.md" {
		t.Fatalf("add should promote B.md phantom, got: %+v", added)
	}

	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove second B.md: %v", err)
	}
	secondDelete, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if len(secondDelete.Phantomed) != 1 {
		t.Fatalf("second delete should phantomize B.md again, got: %+v", secondDelete)
	}

	phantoms := queryNodes(t, dbPath(vault), "phantom")
	var bPhantoms int
	for _, n := range phantoms {
		if n.nodeKey == "phantom:name:b" {
			bPhantoms++
		}
	}
	if bPhantoms != 1 {
		t.Fatalf("expected exactly one B phantom after re-delete, got %d: %+v", bPhantoms, phantoms)
	}
	edges := queryEdges(t, dbPath(vault), "A.md")
	if len(edges) != 1 || edges[0].targetType != linkmodel.NodeTypePhantom || edges[0].targetName != "B" {
		t.Fatalf("A.md should point to the re-created B phantom, got: %+v", edges)
	}
}

func testDiskPaths(paths ...string) []disk.Path {
	result := make([]disk.Path, len(paths))
	for i, path := range paths {
		result[i] = disk.Path(path)
	}
	return result
}

func TestDeleteRemoveFilesKeepsInterruptionRecordWhenSQLRollsBack(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "Note.md", "# Note\n")
	buildTestWrite(t, vault, "Incoming.md", "[[Note]]\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	db := openTestDB(t, index)
	if _, err := db.Exec(`CREATE TRIGGER reject_delete BEFORE DELETE ON nodes
		WHEN OLD.path = 'Note.md'
		BEGIN SELECT RAISE(ABORT, 'delete refused by fixture'); END`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, index)

	_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"Note.md"}, RemoveFiles: true})
	if err == nil || !strings.Contains(err.Error(), "delete refused by fixture") {
		t.Fatalf("delete error = %v", err)
	}
	assertPathAbsent(t, filepath.Join(vault, "Note.md"))
	assertUnchangedRewriteIndex(t, index, before)
	record := requireMutationRecord(t, index)
	if record.Op != "delete" || !slices.Equal(record.Files, []string{"Note.md"}) {
		t.Fatalf("interruption record = %+v", record)
	}
}

func TestDeleteWithoutUsingConfiguration(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "Note.md", "# Note\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "mdhop.toml", "[broken")
	result, err := runMutationWithoutOracle(t, "The intentionally invalid configuration cannot be read by a full build.", func() (*DeleteResult, error) {
		return Delete(vault, DeleteOptions{Files: []string{"Note.md"}, RemoveFiles: true})
	})
	if err != nil || !slices.Equal(result.Deleted, []string{"Note.md"}) {
		t.Fatalf("delete = %+v, %v", result, err)
	}
	assertPathAbsent(t, filepath.Join(vault, "Note.md"))
}
