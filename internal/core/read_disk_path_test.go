package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestReadDiskPathResolverDirectoryChanges(t *testing.T) {
	vault := t.TempDir()
	disk := newReadVaultDiskPathResolver(vault)
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(vault, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	resolve := func(name string) string {
		t.Helper()
		path, err := disk.existingPath(vaultpath.Normalize(name))
		if err != nil {
			t.Fatal(err)
		}
		return string(path)
	}
	write("First.md")
	resolve("First.md")
	write("Second.md")
	resolve("Second.md")
	if err := os.Rename(filepath.Join(vault, "Second.md"), filepath.Join(vault, "Third.md")); err != nil {
		t.Fatal(err)
	}
	resolve("Third.md")
	if _, err := disk.existingPath(vaultpath.Normalize("Second.md")); !os.IsNotExist(err) {
		t.Fatalf("renamed path: %v", err)
	}
	if err := os.Remove(filepath.Join(vault, "First.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := disk.existingPath(vaultpath.Normalize("First.md")); !os.IsNotExist(err) {
		t.Fatalf("removed path: %v", err)
	}
	// A later operation observes newly created entries independently.
	write("Later.md")
	if _, err := newReadVaultDiskPathResolver(vault).existingPath(vaultpath.Normalize("Later.md")); err != nil {
		t.Fatal(err)
	}
}

func TestReadDiskPathResolverSymlinkRetarget(t *testing.T) {
	vault := t.TempDir()
	first, second := t.TempDir(), t.TempDir()
	for _, item := range []struct{ dir, name string }{{first, "First.md"}, {second, "Second.md"}} {
		if err := os.WriteFile(filepath.Join(item.dir, item.name), []byte(item.name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(vault, "alias")
	if err := os.Symlink(first, alias); err != nil {
		t.Fatal(err)
	}
	disk := newReadVaultDiskPathResolver(vault)
	if _, err := disk.existingPath(vaultpath.Normalize("alias/First.md")); err != nil {
		t.Fatal(err)
	}
	// Match metadata to ensure followed directory identity also participates.
	info, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(second, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := disk.existingPath(vaultpath.Normalize("alias/Second.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := disk.existingPath(vaultpath.Normalize("alias/First.md")); !os.IsNotExist(err) {
		t.Fatalf("old target: %v", err)
	}
}

func TestReadDiskPathResolverUnicodeCollision(t *testing.T) {
	vault := t.TempDir()
	actual := filepath.Join(vault, "Re\u0301sume\u0301.md")
	if err := os.WriteFile(actual, []byte("body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	disk := newReadVaultDiskPathResolver(vault)
	if _, err := disk.existingPath(vaultpath.Normalize("Résumé.md")); err != nil {
		t.Fatal(err)
	}
	exact := filepath.Join(vault, "Résumé.md")
	if err := os.WriteFile(exact, []byte("collision\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(vault)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Skip("filesystem aliases NFC/NFD names")
	}
	if _, err := disk.existingPath(vaultpath.Normalize("Résumé.md")); err == nil || !strings.Contains(err.Error(), "ambiguous normalized disk path") {
		t.Fatalf("exact collision: %v", err)
	}
	if err := os.Remove(exact); err != nil {
		t.Fatal(err)
	}
	if _, err := disk.existingPath(vaultpath.Normalize("Résumé.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(actual, exact); err != nil {
		t.Fatal(err)
	}
	if path, err := disk.existingPath(vaultpath.Normalize("Résumé.md")); err != nil || string(path) != exact {
		t.Fatalf("renamed spelling: %s, %v", path, err)
	}
	if _, err := newReadVaultDiskPathResolver(vault).existingPath(vaultpath.Normalize("Résumé.md")); err != nil {
		t.Fatal(err)
	}
}

func TestBuildCachedDiskNamesRejectCollision(t *testing.T) {
	vault := t.TempDir()
	actual := filepath.Join(vault, "Re\u0301sume\u0301.md")
	if err := os.WriteFile(actual, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(dbPath(vault))
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := collectBuildInputs(disk.Path(vault), testIndexFiles(t, dbPath(vault), true), "", buildWikilinkMode{})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareBuild(inputs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Résumé.md"), []byte("collision\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(vault)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Skip("filesystem aliases NFC/NFD names")
	}
	if _, err := readBuildNote(prepared.inputs, vaultpath.Normalize("Résumé.md")); err == nil || !strings.Contains(err.Error(), "ambiguous normalized disk path") {
		t.Fatalf("cached read: %v", err)
	}
	if _, err := buildPrepared(indexfs.FromLocation(disk.Path(dbPath(vault))), prepared); err == nil {
		t.Fatal("publication accepted collision")
	}
	after, err := os.ReadFile(dbPath(vault))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("failed build changed old index")
	}
	assertNoBuildTemps(t, vault)
}

func TestReadHeadSharedResolverFreshness(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(vault, "Note.md")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	source := contentSource{path: "Note.md", signature: signatureOf(info)}
	disk := newReadVaultDiskPathResolver(vault)
	if _, err := readHead(disk, source, 1); err != nil {
		t.Fatal(err)
	}
	writeStaleTestFile(t, path, []byte("changed\n"))
	if _, err := readHead(disk, source, 1); !errors.Is(err, ErrSourceStale) {
		t.Fatalf("stale head: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := readHead(disk, source, 1); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("missing head: %v", err)
	}
}
