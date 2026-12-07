package core

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMoveStrictIndexesDestinationSymlinkContent(t *testing.T) {
	vault := t.TempDir()
	const (
		source      = "old/Alias.md"
		destination = "new/Alias.md"
		target      = ".payload"
		oldContent  = "[link](/A.md)\n"
		newContent  = "# Destination\n\n[link](/B.md)\n"
	)
	writeVaultFile(t, vault, "A.md", "")
	writeVaultFile(t, vault, "B.md", "")
	writeVaultFile(t, vault, "old/"+target, oldContent)
	writeVaultFile(t, vault, "new/"+target, newContent)
	if err := os.Symlink(target, filepath.Join(vault, source)); err != nil {
		t.Fatal(err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := Move(vault, MoveOptions{From: source, To: destination}); err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, filepath.Join(vault, source))
	if raw, err := os.Readlink(filepath.Join(vault, destination)); err != nil || raw != target {
		t.Fatalf("moved symlink = %q, %v; want %q", raw, err, target)
	}
	if got := readVaultFile(t, vault, "old/"+target); got != oldContent {
		t.Errorf("source target = %q, want %q", got, oldContent)
	}
	if got := readVaultFile(t, vault, "new/"+target); got != newContent {
		t.Errorf("destination target = %q, want %q", got, newContent)
	}
	result, err := Query(vault, EntrySpec{File: destination}, QueryOptions{Relations: []string{FieldQueryOutgoing}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Outgoing) != 1 || result.Outgoing[0].Path != "B.md" {
		t.Errorf("outgoing = %+v, want only B.md", result.Outgoing)
	}
	status, err := Status(vault)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Modified)+len(status.Untracked)+len(status.Deleted) != 0 {
		t.Errorf("status = %+v, want clean", status)
	}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	mode := WikilinkStrict
	if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
		t.Errorf("moved index = %v, full build = %v", got, want)
	}
}

func newMoveVault(t *testing.T, files map[string]string) string {
	t.Helper()
	return moveVaultWithBuild(t, files, Build)
}

func newStrictMoveVault(t *testing.T, files map[string]string) string {
	t.Helper()
	return moveVaultWithBuild(t, files, buildStrict)
}

func moveVaultWithBuild(t *testing.T, files map[string]string, build func(string, ...Locations) (*BuildResult, error)) string {
	t.Helper()
	root := t.TempDir()
	vault := filepath.Join(root, "vault")
	if err := os.MkdirAll(vault, 0o755); err != nil {
		t.Fatalf("mkdir vault: %v", err)
	}
	for rel, content := range files {
		writeVaultFile(t, vault, rel, content)
	}
	if _, err := build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	return vault
}

func writeVaultFile(t *testing.T, vault, rel, content string) {
	t.Helper()
	full := filepath.Join(vault, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func readVaultFile(t *testing.T, vault, rel string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(vault, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(content)
}

func assertEdgeRawLinks(t *testing.T, vault, sourcePath string, want []string) {
	t.Helper()
	edges := queryEdges(t, dbPath(vault), sourcePath)
	got := make(map[string]int, len(edges))
	for _, e := range edges {
		got[e.rawLink]++
	}
	for _, raw := range want {
		if got[raw] == 0 {
			t.Fatalf("missing edge rawLink %q for %s; edges: %+v", raw, sourcePath, edges)
		}
		got[raw]--
	}
}
