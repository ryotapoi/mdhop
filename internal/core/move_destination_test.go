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
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func TestMoveDestinationAllowsExternalAncestor(t *testing.T) {
	for _, mode := range []string{"single", "directory", "disk-only", "template-plan", "template-execute"} {
		t.Run(mode, func(t *testing.T) {
			files := map[string]string{
				"src/A.md":    "---\nbucket: late\n---\n[Target](../Target.md)\n",
				"Target.md":   "# Target\n",
				"Incoming.md": "[[src/A]]\n",
			}
			vault := newStrictMoveVault(t, files)
			outside := t.TempDir()
			if mode == "disk-only" {
				writeVaultFile(t, vault, "src/late/data.bin", "unregistered")
			}
			if mode == "directory" {
				files["src/late/Z.md"] = "# Z\n"
				writeVaultFile(t, vault, "src/late/Z.md", files["src/late/Z.md"])
				if _, err := buildStrict(vault); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(vault, "dest"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(vault, "dest/late")); err != nil {
				t.Fatal(err)
			}
			dbBefore := readTestFile(t, dbPath(vault))
			var err error
			switch mode {
			case "single":
				_, err = runMutationMove(t, vault, MoveOptions{From: "src/A.md", To: "dest/late/new/deep/A.md"})
			case "directory", "disk-only":
				_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dest"})
			case "template-plan":
				_, err = PlanMoveTemplate(vault, MoveTemplateOptions{From: "src", Directory: true, Template: "dest/{bucket}/new/deep/{basename}"})
			case "template-execute":
				_, err = runMutationMoveTemplate(t, vault, MoveTemplateOptions{From: "src", Directory: true, Template: "dest/{bucket}/new/deep/{basename}"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "template-plan" {
				for path, want := range files {
					if got := readTestFile(t, filepath.Join(vault, path)); got != want {
						t.Fatalf("plan changed %s", path)
					}
				}
				entries, err := os.ReadDir(outside)
				if err != nil || len(entries) != 0 {
					t.Fatalf("plan changed destination: %v, %v", entries, err)
				}
				if got := readTestFile(t, dbPath(vault)); got != dbBefore {
					t.Fatal("plan changed DB")
				}
				return
			}
			if fileExists(disk.Path(filepath.Join(vault, "src/A.md"))) {
				t.Fatal("source remains")
			}
			if mode == "directory" || mode == "disk-only" {
				if got := readTestFile(t, filepath.Join(vault, "dest/A.md")); got != files["src/A.md"] {
					t.Fatalf("moved content = %q", got)
				}
			} else {
				if got := readTestFile(t, filepath.Join(outside, "new/deep/A.md")); !strings.Contains(got, "../../../../Target.md") {
					t.Fatalf("outgoing link = %q", got)
				}
			}
			if mode == "directory" {
				if got := readTestFile(t, filepath.Join(outside, "Z.md")); got != "# Z\n" {
					t.Fatalf("moved content = %q", got)
				}
			}
			if mode == "disk-only" {
				if got := readTestFile(t, filepath.Join(outside, "data.bin")); got != "unregistered" {
					t.Fatalf("disk-only content = %q", got)
				}
			}
		})
	}
}

func TestMoveDirAliasedDestinationCollision(t *testing.T) {
	for _, mode := range []string{"internal", "external", "disk-only", "rollback-failure", "distinct-names"} {
		t.Run(mode, func(t *testing.T) {
			second := "X.md"
			if mode == "distinct-names" || mode == "disk-only" {
				second = "Y.md"
			}
			files := map[string]string{
				"src/one/X.md":      "# One\n[Target](../../Target.md)\n",
				"src/two/" + second: "# Two\n[Target](../../Target.md)\n",
				"Target.md":         "# Target\n",
				"Incoming.md":       "[[src/one/X]]\n[[src/two/" + strings.TrimSuffix(second, ".md") + "]]\n",
			}
			vault := newMoveVault(t, files)
			target := t.TempDir()
			if mode == "internal" {
				target = filepath.Join(vault, "actual")
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "disk-only" {
				// Distinct registered names let the two disk-only files reach rename.
				writeVaultFile(t, vault, "src/one/data.bin", "one")
				writeVaultFile(t, vault, "src/two/data.bin", "two")
				files["src/one/data.bin"] = "one"
				files["src/two/data.bin"] = "two"
			}
			for _, dir := range []string{"one", "two"} {
				if err := os.MkdirAll(filepath.Join(vault, "dest/deep"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(vault, "dest/deep", dir)); err != nil {
					t.Fatal(err)
				}
			}
			nodesBefore := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
			edgesBefore := make(map[string][]edgeRow)
			for path := range files {
				edgesBefore[path] = queryEdges(t, dbPath(vault), path)
			}
			if mode == "rollback-failure" {
				oldRename := mutation.TestHooks.Rename
				mutation.TestHooks.Rename = func(fromPath, toPath disk.Path) error {
					from, to := string(fromPath), string(toPath)
					if strings.HasPrefix(from, filepath.Join(vault, "dest/deep")+string(filepath.Separator)) {
						return errors.New("rollback rename blocked")
					}
					return oldRename(disk.Path(from), disk.Path(to))
				}
				t.Cleanup(func() { mutation.TestHooks.Rename = oldRename })
			}
			result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dest/deep"})
			if mode == "distinct-names" {
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"X.md", "Y.md"} {
					if !fileExists(disk.Path(filepath.Join(target, name))) {
						t.Fatalf("missing %s", name)
					}
				}
				return
			}
			if result != nil || !errors.Is(err, ErrAlreadyExistsOnDisk) {
				t.Fatalf("result = %v, error = %v, want collision", result, err)
			}
			if mode == "rollback-failure" {
				for _, want := range []string{"rollback failed", "could not move back dest/deep/one/X.md -> src/one/X.md", "rollback rename blocked", "mdhop build"} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("error missing %q: %v", want, err)
					}
				}
				return
			}
			for path, want := range files {
				if got := readTestFile(t, filepath.Join(vault, path)); got != want {
					t.Fatalf("%s not restored: %q", path, got)
				}
				if got := queryEdges(t, dbPath(vault), path); !reflect.DeepEqual(got, edgesBefore[path]) {
					t.Fatalf("%s edges changed: %v", path, got)
				}
			}
			if got := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote); !reflect.DeepEqual(got, nodesBefore) {
				t.Fatalf("nodes changed: %v", got)
			}
			for _, name := range []string{"X.md", "Y.md", "data.bin"} {
				if fileExists(disk.Path(filepath.Join(target, name))) {
					t.Fatalf("destination remains: %s", name)
				}
			}
		})
	}
}

func TestMoveDestinationAllowsInternalAncestorAndSymlinkRoot(t *testing.T) {
	vault := newMoveVault(t, map[string]string{"A.md": "# A\n"})
	if err := os.Mkdir(filepath.Join(vault, "actual"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(vault, "actual"), filepath.Join(vault, "dest")); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "vault")
	if err := os.Symlink(vault, root); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMove(t, root, MoveOptions{From: "A.md", To: "dest/new/deep/A.md"}); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(vault, "actual/new/deep/A.md")); got != "# A\n" {
		t.Fatalf("moved content = %q", got)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM nodes WHERE path = 'dest/new/deep/A.md'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("destination nodes = %d, want 1", count)
	}
}

func TestWritablePathMissingAncestorBoundary(t *testing.T) {
	vault := t.TempDir()
	if err := os.Symlink(filepath.Join(vault, "missing"), filepath.Join(vault, "dangling")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"dangling", "dangling/new/deep/A.md"} {
		if err := mutation.ValidateVaultWritePath(disk.Path(vault), disk.Path(filepath.Join(vault, path))); err == nil {
			t.Fatalf("accepted dangling symlink: %s", path)
		}
	}
	if err := mutation.ValidateVaultWritePath(disk.Path(vault), disk.Path(filepath.Join(vault, "new/deep/A.md"))); err != nil {
		t.Fatalf("rejected missing ordinary ancestors: %v", err)
	}
}

func TestMoveDestinationRejectsLateDanglingSymlink(t *testing.T) {
	files := map[string]string{
		"src/A.md":    "# A\n",
		"src/B.md":    "# B\n",
		"Incoming.md": "[[src/A]]\n[[src/B]]\n",
	}
	vault := newMoveVault(t, files)
	before := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
	dest := filepath.Join(vault, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	var occupied, firstMoved disk.Path
	oldRename := mutation.TestHooks.Rename
	t.Cleanup(func() { mutation.TestHooks.Rename = oldRename })
	mutation.TestHooks.Rename = func(from, to disk.Path) error {
		if occupied == "" {
			firstMoved = to
			other := "A.md"
			if disk.Base(from) == other {
				other = "B.md"
			}
			occupied = disk.Join(disk.Path(dest), other)
			if err := os.Symlink("missing", string(occupied)); err != nil {
				return err
			}
		}
		return oldRename(from, to)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dest"})
	if result != nil || !errors.Is(err, ErrAlreadyExistsOnDisk) {
		t.Fatalf("result = %v, error = %v, want destination collision", result, err)
	}
	if target, err := os.Readlink(string(occupied)); err != nil || target != "missing" {
		t.Fatalf("late symlink = %q, %v", target, err)
	}
	if _, err := disk.Lstat(firstMoved); !os.IsNotExist(err) {
		t.Errorf("first destination still exists or cannot be checked: %v", err)
	}
	for path, want := range files {
		if got := readVaultFile(t, vault, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if after := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote); !reflect.DeepEqual(after, before) {
		t.Errorf("index changed: %v", after)
	}
	if _, err := disk.Lstat(disk.Path(dbPath(vault) + mutationRecordSuffix)); !os.IsNotExist(err) {
		t.Errorf("mutation record still exists or cannot be checked: %v", err)
	}
}

func TestMoveDestinationPreservesEntryCreatedAtRename(t *testing.T) {
	files := map[string]string{
		"src/A.md":    "[Target](../Target.md)\n",
		"src/B.md":    "[Target](../Target.md)\n",
		"Target.md":   "# Target\n",
		"Incoming.md": "[[src/A]]\n[[src/B]]\n",
	}
	vault := newMoveVault(t, files)
	destination := disk.Join(disk.Path(vault), "dest", "nested")
	if err := os.MkdirAll(string(destination), 0o755); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	before := readTestFile(t, index)
	const external = "external save\n"
	rename := mutation.TestHooks.Rename
	t.Cleanup(func() { mutation.TestHooks.Rename = rename })
	var moved, occupied disk.Path
	mutation.TestHooks.Rename = func(from, to disk.Path) error {
		if disk.Dir(to) == destination {
			if moved == "" {
				moved = to
			} else {
				occupied = to
				if err := os.WriteFile(string(to), []byte(external), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		return rename(from, to)
	}

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dest/nested"})
	if occupied == "" {
		t.Fatal("second destination was not reached")
	}
	if got := readTestFile(t, string(occupied)); got != external {
		t.Errorf("late destination content = %q, want %q", got, external)
	}
	if result != nil || !errors.Is(err, ErrAlreadyExistsOnDisk) {
		t.Fatalf("result = %v, error = %v, want destination collision", result, err)
	}
	if !strings.HasSuffix(err.Error(), "dest/nested/"+disk.Base(occupied)) {
		t.Errorf("collision does not report the relative destination: %v", err)
	}
	assertPathAbsent(t, string(moved))
	for path, want := range files {
		if got := readVaultFile(t, vault, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if got := readTestFile(t, index); got != before {
		t.Error("failed move published an index update")
	}
	assertPathAbsent(t, index+mutationRecordSuffix)
}

func TestMoveDirRejectsDiskOnlyNormalizedDestinations(t *testing.T) {
	const nfd, nfc = "Cafe\u0301.bin", "Café.bin"
	files := map[string]string{"src/Anchor.md": "# Anchor\n", "Incoming.md": "[[src/Anchor]]\n"}
	vault := newMoveVault(t, files)
	decomposed := filepath.Join("src", nfd)
	composed := filepath.Join("src", nfc)
	writeVaultFile(t, vault, decomposed, "decomposed")
	if _, err := os.Lstat(filepath.Join(vault, composed)); err == nil {
		t.Skip("filesystem aliases NFC/NFD names")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	writeVaultFile(t, vault, composed, "composed")
	files[decomposed] = "decomposed"
	files[composed] = "composed"
	before := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dest"})
	if result != nil || !errors.Is(err, ErrAlreadyExistsOnDisk) {
		t.Fatalf("result = %v, error = %v, want destination collision", result, err)
	}
	if _, err := os.Lstat(filepath.Join(vault, "dest")); !os.IsNotExist(err) {
		t.Errorf("destination remains: %v", err)
	}
	for path, want := range files {
		if got := readVaultFile(t, vault, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if after := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote); !reflect.DeepEqual(after, before) {
		t.Errorf("index changed: %v", after)
	}
}
