package core

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMoveStrictPreservesWikilinkToRepeatedMarkdownSuffix(t *testing.T) {
	const (
		from    = "docs/A.md"
		to      = "new/N.md.md"
		source  = "source.md"
		oldLink = "[[docs/A]]"
		newLink = "[[new/N.md.md]]"
	)
	vault := newStrictMoveVault(t, map[string]string{
		from:         "# Moved note\n",
		"new/N.md":   "# Same directory\n",
		"other/N.md": "# Other directory\n",
		source:       oldLink + "\n",
	})
	indexBefore := string(mustReadFile(t, dbPath(vault)))
	opts := MoveOptions{From: from, To: to}
	want := []RewrittenLink{{File: source, OldLink: oldLink, NewLink: newLink}}
	plan, err := PlanMove(vault, opts)
	if err != nil {
		t.Fatalf("plan move: %v", err)
	}
	if !slices.Equal(plan.Rewritten, want) {
		t.Errorf("planned rewrites = %+v, want %+v", plan.Rewritten, want)
	}
	assertPathAbsent(t, filepath.Join(vault, to))
	if got := readVaultFile(t, vault, from); got != "# Moved note\n" {
		t.Errorf("source note after dry-run = %q", got)
	}
	if got := readVaultFile(t, vault, source); got != oldLink+"\n" {
		t.Errorf("incoming link after dry-run = %q, want %q", got, oldLink+"\n")
	}
	if got := string(mustReadFile(t, dbPath(vault))); got != indexBefore {
		t.Error("dry-run changed the index")
	}
	result, err := runMutationMove(t, vault, opts)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if !slices.Equal(result.Rewritten, want) {
		t.Errorf("applied rewrites = %+v, want %+v", result.Rewritten, want)
	}
	assertPathAbsent(t, filepath.Join(vault, from))
	if got := readVaultFile(t, vault, to); got != "# Moved note\n" {
		t.Errorf("moved note = %q", got)
	}
	if got := readVaultFile(t, vault, source); got != newLink+"\n" {
		t.Errorf("incoming link after move = %q, want %q", got, newLink+"\n")
	}
	requireWikilinkTarget(t, vault, source, newLink, to, 1)
}

func TestMoveStrictPreservesRelativeSelfLinkToRepeatedMarkdownSuffix(t *testing.T) {
	const (
		from    = "docs/A.md"
		to      = "new/N.md.md"
		oldLink = "[[./A]]"
		newLink = "[[./N.md.md]]"
	)
	vault := newStrictMoveVault(t, map[string]string{
		from:       "self " + oldLink + "\n",
		"new/N.md": "# Other note\n",
	})
	indexBefore := mustReadFile(t, dbPath(vault))
	opts := MoveOptions{From: from, To: to}
	want := []RewrittenLink{{File: to, OldLink: oldLink, NewLink: newLink}}
	plan, err := PlanMove(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Rewritten, want) {
		t.Errorf("planned rewrites = %+v, want %+v", plan.Rewritten, want)
	}
	assertPathAbsent(t, filepath.Join(vault, to))
	if got := readVaultFile(t, vault, from); got != "self "+oldLink+"\n" {
		t.Errorf("source after dry-run = %q", got)
	}
	if !slices.Equal(mustReadFile(t, dbPath(vault)), indexBefore) {
		t.Error("dry-run changed the index")
	}
	result, err := runMutationMove(t, vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Rewritten, want) {
		t.Errorf("applied rewrites = %+v, want %+v", result.Rewritten, want)
	}
	assertPathAbsent(t, filepath.Join(vault, from))
	if got := readVaultFile(t, vault, to); got != "self "+newLink+"\n" {
		t.Errorf("moved content = %q", got)
	}
	requireWikilinkTarget(t, vault, to, newLink, to, 1)
	if _, err := buildFullStrict(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, to, newLink, to, 1)
}

func TestMoveDirStrictPreservesRelativeLinksToMovedNotes(t *testing.T) {
	const (
		repeated = "[[../N.md.md#Heading|shown]]"
		ordinary = "[[../N]]"
		source   = "new/sub/A.md"
	)
	content := repeated + "\n" + ordinary + "\n"
	vault := newStrictMoveVault(t, map[string]string{
		"docs/sub/A.md": content,
		"docs/N.md":     "# Other note\n",
		"docs/N.md.md":  "# Heading\n",
	})
	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "docs", ToDir: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rewritten) != 0 {
		t.Errorf("directory move rewrote links that already point to the moved notes: %+v", result.Rewritten)
	}
	if got := readVaultFile(t, vault, source); got != content {
		t.Errorf("moved content = %q, want %q", got, content)
	}
	requireWikilinkTarget(t, vault, source, repeated, "new/N.md.md", 1)
	requireWikilinkTarget(t, vault, source, ordinary, "new/N.md", 2)
	if _, err := buildFullStrict(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, source, repeated, "new/N.md.md", 1)
	requireWikilinkTarget(t, vault, source, ordinary, "new/N.md", 2)
}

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
	if _, err := runMutationMove(t, vault, MoveOptions{From: source, To: destination}); err != nil {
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
	if len(result.Outgoing.Value()) != 1 || result.Outgoing.Value()[0].Path != "B.md" {
		t.Errorf("outgoing = %+v, want only B.md", result.Outgoing.Value())
	}
	status, err := Status(vault)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Modified)+len(status.Untracked)+len(status.Deleted) != 0 {
		t.Errorf("status = %+v, want clean", status)
	}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	mode := linkmodel.WikilinkStrict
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
