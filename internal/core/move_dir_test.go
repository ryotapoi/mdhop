package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func assertMoveDirNodeMtimeMatchesDisk(t *testing.T, vault, path string) int64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(vault, path))
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	assertIndexCurrent(t, vault, path)
	return info.ModTime().Unix()
}

func TestMoveDir_Basic(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	if len(result.Moved) != 3 {
		t.Fatalf("expected 3 moved files, got %d", len(result.Moved))
	}

	for _, m := range result.Moved {
		if fileExists(disk.FromOS(filepath.Join(vault, m.From))) {
			t.Errorf("%s should not exist on disk", m.From)
		}
		if !fileExists(disk.FromOS(filepath.Join(vault, m.To))) {
			t.Errorf("%s should exist on disk", m.To)
		}
	}

	notes := queryNodes(t, vault, "note")
	for _, n := range notes {
		if strings.HasPrefix(n.path, "sub/") {
			t.Errorf("DB still has old path: %s", n.path)
		}
	}
	var foundA, foundB, foundX bool
	for _, n := range notes {
		switch n.path {
		case "newdir/A.md":
			foundA = true
		case "newdir/B.md":
			foundB = true
		case "newdir/inner/X.md":
			foundX = true
		}
	}
	if !foundA || !foundB || !foundX {
		t.Errorf("DB missing new paths: A=%v B=%v X=%v", foundA, foundB, foundX)
	}
}

func TestMoveDir_NoFiles(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "nonexist", ToDir: "newdir"})
	if err == nil || !strings.Contains(err.Error(), "no files registered under directory") {
		t.Errorf("expected 'no files' error, got: %v", err)
	}
}

func TestMoveDir_DestConflict(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "src", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "dst", "A.md"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dst"})
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Errorf("expected 'already registered' error, got: %v", err)
	}
}

func TestMoveDir_BatchMultipleCollateralCollisions(t *testing.T) {
	const original = "[[readme]] [[e\u0301]] [[readme]] ![[icon.png]] ![[re\u0301sume\u0301.pdf]] [[C]] [[old/readme]] [[Stay]] ![[stay.svg]]\n"
	const wantRef = "[[old/readme]] [[old/é]] [[old/readme]] ![[old/icon.png]] ![[old/résumé.pdf]] [[dst/README]] [[old/readme]] [[Stay]] ![[stay.svg]]\n"
	vault := newStrictMoveVault(t, map[string]string{
		"old/readme.md": "old\n", "old/é.md": "old\n",
		"old/icon.png": "old", "old/résumé.pdf": "old",
		"Stay.md": "root\n", "stay.svg": "root",
		"src/C.md": "[[readme]] ![[old/icon.png]] [[D]]\n", "src/D.md": "moved\n",
		"src/one.png": "moved", "src/two.pdf": "moved",
		"src/Stay.md": "moved\n", "src/stay.svg": "moved",
		"ref.md": original,
	})
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	moves, err := loadMovesFromDB(db, "src")
	if err != nil {
		t.Fatal(err)
	}
	destinations := map[string]string{
		"src/C.md": "dst/README.md", "src/D.md": "dst/É.md",
		"src/one.png": "dst/ICON.PNG", "src/two.pdf": "dst/RÉSUMÉ.PDF",
	}
	for i := range moves {
		from := moves[i].from.String()
		to, ok := destinations[from]
		if !ok {
			to = "dst/" + strings.TrimPrefix(from, "src/")
		}
		moves[i].to = vaultpath.Normalize(to)
	}
	diskPaths := newReadVaultDiskPathResolver(vault)
	needDiskMove, err := classifyDiskState(diskPaths, moves)
	if err != nil {
		t.Fatal(err)
	}
	_, err = WithIndexMutation(vault, Locations{}, func(writer *IndexOperations) (*MoveDirResult, error) {
		index, err := openWriteIndexAt(writer.indexFiles.dbPath)
		if err != nil {
			return nil, err
		}
		defer index.Close()
		return executeMoves(writer.session, diskPaths, index, writer.config, &moveBatch{moves: moves, needDiskMove: needDiskMove}, testIndexFiles(t, dbPath(vault), true), MoveDirOptions{FromDir: "src", ToDir: "dst"})
	})
	if err != nil {
		t.Fatalf("execute batch: %v", err)
	}
	assertResult := func() {
		t.Helper()
		if got := readVaultFile(t, vault, "ref.md"); got != wantRef {
			t.Errorf("ref.md = %q, want %q", got, wantRef)
		}
		if got := readVaultFile(t, vault, "dst/README.md"); got != "[[old/readme]] ![[old/icon.png]] [[dst/É]]\n" {
			t.Errorf("moved source = %q", got)
		}
		want := map[string]string{
			"[[old/readme]]": "old/readme.md", "[[old/é]]": "old/é.md",
			"[[old/icon.png]]": "old/icon.png", "[[old/résumé.pdf]]": "old/résumé.pdf",
			"[[dst/README]]": "dst/README.md", "[[Stay]]": "Stay.md", "[[stay.svg]]": "stay.svg",
		}
		edges := queryEdges(t, vault, "ref.md")
		if len(edges) != 9 {
			t.Fatalf("ref edges = %+v, want nine occurrences", edges)
		}
		counts := make(map[string]int)
		for _, edge := range edges {
			if target, ok := want[edge.rawLink]; !ok || edge.targetLabel != target {
				t.Errorf("unexpected ref edge: %+v", edge)
			}
			counts[edge.rawLink]++
		}
		for raw := range want {
			count := 1
			if raw == "[[old/readme]]" {
				count = 3
			}
			if counts[raw] != count {
				t.Errorf("%s count = %d, want %d", raw, counts[raw], count)
			}
		}
		movedEdges := queryEdges(t, vault, "dst/README.md")
		wantMoved := map[string]string{
			"[[old/readme]]": "old/readme.md", "[[old/icon.png]]": "old/icon.png", "[[dst/É]]": "dst/É.md",
		}
		if len(movedEdges) != len(wantMoved) {
			t.Fatalf("moved edges = %+v", movedEdges)
		}
		for _, edge := range movedEdges {
			if target, ok := wantMoved[edge.rawLink]; !ok || edge.targetLabel != target {
				t.Errorf("unexpected moved edge: %+v", edge)
			}
		}
	}
	assertResult()
	if _, err := buildFullStrict(vault); err != nil {
		t.Fatalf("full rebuild: %v", err)
	}
	assertResult()
}

func TestMoveDir_CollateralRootPriority(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	for _, rw := range result.Rewritten {
		if rw.File == "B.md" && rw.OldLink == "[[A]]" {
			t.Errorf("B.md [[A]] should NOT be rewritten (root priority), got %s", rw.NewLink)
		}
	}
}

func TestMoveDir_MutualRelativeLinksMoveTogether(t *testing.T) {
	vault := newStrictMoveVault(t, map[string]string{
		"old/a.md": "[[./b]]\n[b](./b.md)\n",
		"old/b.md": "[[./a]]\n[a](./a.md)\n",
	})

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}
	for _, rw := range result.Rewritten {
		if rw.File == "new/a.md" || rw.File == "new/b.md" {
			t.Fatalf("relative links between moved files should not be rewritten, got: %+v", result.Rewritten)
		}
	}

	if got := readVaultFile(t, vault, "new/a.md"); got != "[[./b]]\n[b](./b.md)\n" {
		t.Fatalf("new/a.md = %q", got)
	}
	if got := readVaultFile(t, vault, "new/b.md"); got != "[[./a]]\n[a](./a.md)\n" {
		t.Fatalf("new/b.md = %q", got)
	}
	assertEdgeRawLinks(t, vault, "new/a.md", []string{"[[./b]]", "[b](./b.md)"})
	assertEdgeRawLinks(t, vault, "new/b.md", []string{"[[./a]]", "[a](./a.md)"})
}

func TestMoveDir_AlreadyMoved(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(vault, "newdir", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A.md", "B.md"} {
		if err := os.Rename(
			filepath.Join(vault, "sub", name),
			filepath.Join(vault, "newdir", name),
		); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(
		filepath.Join(vault, "sub", "inner", "X.md"),
		filepath.Join(vault, "newdir", "inner", "X.md"),
	); err != nil {
		t.Fatal(err)
	}

	for path, content := range map[string]string{
		"sub/image.png":    "residual source",
		"newdir/image.png": "existing destination",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir (already moved): %v", err)
	}

	if len(result.Moved) != 4 {
		t.Errorf("expected 4 reported files, got %d", len(result.Moved))
	}

	for path, want := range map[string]string{
		"sub/image.png":    "residual source",
		"newdir/image.png": "existing destination",
	} {
		content, err := os.ReadFile(filepath.Join(vault, path))
		if err != nil || string(content) != want {
			t.Errorf("residual asset %s = %q, %v; want %q", path, content, err, want)
		}
	}

	notes := queryNodes(t, vault, "note")
	var found bool
	for _, n := range notes {
		if n.path == "newdir/A.md" {
			found = true
		}
	}
	if !found {
		t.Error("DB should contain newdir/A.md")
	}
}

func TestMoveDir_UsesExistingDestinationParentSpelling(t *testing.T) {
	for _, mode := range []string{"normal", "already-moved"} {
		t.Run(mode, func(t *testing.T) {
			vault := newMoveVault(t, map[string]string{
				"Src/foo.md": "# Foo\n",
				"Index.md":   "[[Src/foo]]\n",
			})
			parent := filepath.Join(vault, "DEST")
			if err := os.Mkdir(parent, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(vault, "dest")); os.IsNotExist(err) {
				t.Skip("filesystem distinguishes case")
			} else if err != nil {
				t.Fatal(err)
			}
			if mode == "already-moved" {
				if err := os.Rename(filepath.Join(vault, "Src"), filepath.Join(parent, "new")); err != nil {
					t.Fatal(err)
				}
			}

			result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "Src", ToDir: "dest/new"})
			if err != nil {
				t.Fatal(err)
			}

			const to = "DEST/new/foo.md"
			want := []MovedFile{{From: "Src/foo.md", To: to}}
			if !reflect.DeepEqual(result.Moved, want) {
				t.Errorf("moved = %+v, want %+v", result.Moved, want)
			}
			var observed string
			err = filepath.WalkDir(vault, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.Name() != "foo.md" {
					return err
				}
				observed, err = filepath.Rel(vault, path)
				return err
			})
			if err != nil || observed != to {
				t.Errorf("enumerated path = %q, %v, want %q", observed, err, to)
			}
			notes := queryNodes(t, vault, "note")
			var indexed []string
			for _, note := range notes {
				if note.path != "Index.md" {
					indexed = append(indexed, note.path)
				}
			}
			if !reflect.DeepEqual(indexed, []string{to}) {
				t.Errorf("indexed moved notes = %q, want [%q]", indexed, to)
			}
			if got := readVaultFile(t, vault, "Index.md"); got != "[[DEST/new/foo]]\n" {
				t.Errorf("incoming link = %q", got)
			}
			status, err := Status(vault)
			if err != nil || len(status.Deleted)+len(status.Modified)+len(status.Untracked) != 0 {
				t.Errorf("immediate status = %+v, %v, want clean", status, err)
			}
		})
	}
}

func TestMoveDir_Overlap(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "sub/inner"})
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Errorf("expected overlap error, got: %v", err)
	}
}

func TestMoveDir_VaultEscape(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "../outside"})
	if err == nil || !strings.Contains(err.Error(), "escapes vault") {
		t.Errorf("expected vault escape error, got: %v", err)
	}

	_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "/abs/path", ToDir: "newdir"})
	if err == nil || !strings.Contains(err.Error(), "vault-relative") {
		t.Errorf("expected absolute path error for from, got: %v", err)
	}
	_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "/abs/path"})
	if err == nil || !strings.Contains(err.Error(), "vault-relative") {
		t.Errorf("expected absolute path error for to, got: %v", err)
	}
}

func TestMoveDir_DestExistsOnDisk(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(vault, "newdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "newdir", "A.md"), []byte("conflict\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err == nil || !strings.Contains(err.Error(), "already exists on disk") {
		t.Errorf("expected 'already exists on disk' error, got: %v", err)
	}
}

func TestMoveDir_PhantomPromotion(t *testing.T) {
	vault := newMoveVault(t, map[string]string{"Root.md": "[X](newdir/X.md)\n", "sub/X.md": "content\n"})
	if phantoms := queryNodes(t, vault, linkmodel.NodeTypePhantom); len(phantoms) != 1 || phantoms[0].name != "X" {
		t.Fatalf("phantoms before move = %+v, want phantom X", phantoms)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}
	if len(result.Moved) != 1 || result.Moved[0] != (MovedFile{From: "sub/X.md", To: "newdir/X.md"}) {
		t.Fatalf("Moved = %+v, want sub/X.md → newdir/X.md", result.Moved)
	}
	if _, err := os.Stat(filepath.Join(vault, "newdir", "X.md")); err != nil {
		t.Fatalf("moved note missing: %v", err)
	}
	for _, phantom := range queryNodes(t, vault, linkmodel.NodeTypePhantom) {
		if phantom.name == "X" {
			t.Fatal("phantom X should be removed after promotion")
		}
	}
	edges := queryEdges(t, vault, "Root.md")
	if len(edges) != 1 || edges[0].targetType != linkmodel.NodeTypeNote || edges[0].targetLabel != "newdir/X.md" {
		t.Fatalf("Root.md edge = %+v, want edge to moved note", edges)
	}
}

func TestMoveDir_DiskOnlyDestinationCollision(t *testing.T) {
	for _, destination := range []string{"file", "dangling symlink"} {
		t.Run(destination, func(t *testing.T) {
			vault := t.TempDir()
			for _, dir := range []string{"src", "dst"} {
				if err := os.MkdirAll(filepath.Join(vault, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			files := map[string]string{
				"src/Note.md": "[outside](../Outside.md)\n",
				"Outside.md":  "[[src/Note]]\n",
			}
			for path, content := range files {
				if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vault, "src/image.png"), []byte("source image"), 0o644); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(vault, "dst/image.png")
			if destination == "file" {
				if err := os.WriteFile(target, []byte("destination image"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink("missing.png", target); err != nil {
				t.Fatal(err)
			}

			snapshot := func() map[string]string {
				t.Helper()
				entries := make(map[string]string)
				err := filepath.WalkDir(vault, func(path string, d os.DirEntry, err error) error {
					if err != nil {
						return err
					}
					rel, err := filepath.Rel(vault, path)
					if err != nil {
						return err
					}
					switch {
					case d.IsDir():
						entries[rel] = "directory"
					case d.Type()&os.ModeSymlink != 0:
						target, err := os.Readlink(path)
						if err != nil {
							return err
						}
						entries[rel] = "symlink:" + target
					default:
						content, err := os.ReadFile(path)
						if err != nil {
							return err
						}
						entries[rel] = "file:" + string(content)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				return entries
			}
			before := snapshot()
			_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dst"})
			if !errors.Is(err, ErrAlreadyExistsOnDisk) {
				t.Errorf("MoveDir error = %v, want ErrAlreadyExistsOnDisk", err)
			} else if !strings.Contains(err.Error(), "dst/image.png") {
				t.Errorf("error should identify destination: %v", err)
			}
			if after := snapshot(); !reflect.DeepEqual(after, before) {
				for path, content := range before {
					if after[path] != content {
						t.Errorf("vault entry changed: %s", path)
					}
				}
				for path := range after {
					if _, ok := before[path]; !ok {
						t.Errorf("unexpected vault entry: %s", path)
					}
				}
			}
		})
	}
}

func TestMoveDir_HiddenFilesIgnored(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if err := os.WriteFile(filepath.Join(vault, "sub", ".DS_Store"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir should succeed with hidden files: %v", err)
	}
	if len(result.Moved) == 0 {
		t.Error("expected files to be moved")
	}
	if _, err := os.Stat(filepath.Join(vault, "sub", ".DS_Store")); err != nil {
		t.Errorf("hidden file should remain at source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "newdir", ".DS_Store")); !os.IsNotExist(err) {
		t.Errorf("hidden file should not be moved to destination, got %v", err)
	}
}

func TestMoveDir_ConsecutiveWithCrossLinks(t *testing.T) {
	vault := t.TempDir()

	for _, d := range []string{"resources", "thoughts", "notes"} {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	files := map[string]string{
		"resources/ResA.md": "# Resource A\n\nSee also: [[thoughts/ThoB]]\n",
		"thoughts/ThoB.md":  "# Thought B\n\nRelated: [[resources/ResA]]\n",
		"notes/Hub.md":      "[[resources/ResA]]\n[[thoughts/ThoB]]\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	resAMtime := setRollbackTestMtime(t, filepath.Join(vault, "resources", "ResA.md")).Unix()
	thoBMtime := setRollbackTestMtime(t, filepath.Join(vault, "thoughts", "ThoB.md")).Unix()

	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "resources", ToDir: "notes"})
	if err != nil {
		t.Fatalf("first MoveDir: %v", err)
	}
	if got := assertMoveDirNodeMtimeMatchesDisk(t, vault, "thoughts/ThoB.md"); got == thoBMtime {
		t.Fatal("thoughts/ThoB.md mtime should change after rewrite")
	}
	if got := assertMoveDirNodeMtimeMatchesDisk(t, vault, "notes/ResA.md"); got != resAMtime {
		t.Fatalf("notes/ResA.md mtime = %d, want %d", got, resAMtime)
	}

	_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "thoughts", ToDir: "notes"})
	if err != nil {
		t.Fatalf("second MoveDir should succeed but got: %v", err)
	}

	resA, err := os.ReadFile(filepath.Join(vault, "notes", "ResA.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(resA)
	if !strings.Contains(s, "[[notes/ThoB]]") && !strings.Contains(s, "[[ThoB]]") {
		t.Errorf("ResA.md should reference ThoB after second move, got: %s", s)
	}
}

func TestMoveDir_ToRootNormalizesDestinations(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"src/A.md":      "root destination\n",
		"src/image.png": "image",
		"notes/A.md":    "local namesake\n",
		"notes/Ref.md":  "[[src/A]]\n![[src/image.png]]\n",
	} {
		full := filepath.Join(vault, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "src", "extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "."})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}
	if len(result.Rewritten) != 2 {
		t.Errorf("Rewritten = %+v, want both links in notes/Ref.md", result.Rewritten)
	}
	wantMoves := map[string]string{"src/A.md": "A.md", "src/image.png": "image.png", "src/extra.txt": "extra.txt"}
	if len(result.Moved) != len(wantMoves) {
		t.Fatalf("moved %d files, want %d", len(result.Moved), len(wantMoves))
	}
	for _, moved := range result.Moved {
		if want, ok := wantMoves[moved.From]; !ok || moved.To != want {
			t.Errorf("move %s -> %s, want %s", moved.From, moved.To, want)
		}
	}
	for from, to := range wantMoves {
		if fileExists(disk.FromOS(filepath.Join(vault, from))) || !fileExists(disk.FromOS(filepath.Join(vault, to))) {
			t.Errorf("disk move %s -> %s incomplete", from, to)
		}
	}

	wantTypes := map[string]linkmodel.NodeType{"A.md": linkmodel.NodeTypeNote, "image.png": linkmodel.NodeTypeAsset}
	for _, node := range readIndexGraph(t, vault).Nodes {
		if strings.HasPrefix(node.Path, "./") || strings.HasPrefix(node.Path, "src/") {
			t.Errorf("noncanonical node path %q", node.Path)
		}
		if want, ok := wantTypes[node.Path]; ok {
			if node.Type != want {
				t.Errorf("node type for %s = %s, want %s", node.Path, node.Type, want)
			}
			delete(wantTypes, node.Path)
		}
	}
	if len(wantTypes) != 0 {
		t.Errorf("missing indexed paths: %v", wantTypes)
	}

	content, err := os.ReadFile(filepath.Join(vault, "notes", "Ref.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "[[A]]\n![[image.png]]\n" {
		t.Errorf("rewritten reference = %q", content)
	}
	for link, want := range map[string]string{"[[A]]": "A.md", "[[image.png]]": "image.png"} {
		resolved, err := Resolve(vault, "notes/Ref.md", link)
		if err != nil {
			t.Errorf("resolve %s: %v", link, err)
		} else if resolved.Path != want || !resolved.Exists {
			t.Errorf("resolve %s = %+v, want %s", link, resolved, want)
		}
	}
	for _, opts := range []MoveOptions{{From: "A.md", To: "Renamed.md"}, {From: "image.png", To: "renamed.png"}} {
		if _, err := runMutationMove(t, vault, opts); err != nil {
			t.Errorf("follow-up Move(%+v): %v", opts, err)
		}
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("rebuild after follow-up moves: %v", err)
	}
	for link, want := range map[string]string{"[[Renamed]]": "Renamed.md", "[[renamed.png]]": "renamed.png"} {
		resolved, err := Resolve(vault, "notes/Ref.md", link)
		if err != nil {
			t.Errorf("resolve after rebuild %s: %v", link, err)
		} else if resolved.Path != want || !resolved.Exists {
			t.Errorf("resolve after rebuild %s = %+v, want %s", link, resolved, want)
		}
	}
}
