package core

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMutationDirectoryEnumeration(t *testing.T) {
	for _, operation := range []string{
		"add", "move", "move-directory", "move-template-plan", "move-template",
		"convert", "repair", "simplify", "disambiguate-scan",
	} {
		t.Run(operation, func(t *testing.T) {
			counts := make(map[int]int)
			for _, size := range []int{32, 128} {
				t.Run(fmt.Sprint(size), func(t *testing.T) {
					if strings.HasPrefix(operation, "move") {
						counts[size] = measureMoveEnumeration(t, operation, size)
					} else {
						counts[size] = measureRewriteEnumeration(t, operation, size)
					}
				})
			}
			if counts[128] > 4*counts[32] {
				t.Errorf("ReadDir returned %d entries at 32 notes and %d at 128 notes", counts[32], counts[128])
			}
		})
	}
}

func countVaultDirectoryEntries(t *testing.T, vault string, operation func()) int {
	t.Helper()
	readDir := disk.ReadDir
	defer func() { disk.ReadDir = readDir }()
	prefix := vault + string(filepath.Separator)
	entries := 0
	disk.ReadDir = func(path disk.Path) ([]os.DirEntry, error) {
		result, err := readDir(path)
		if path.String() == vault || strings.HasPrefix(path.String(), prefix) {
			entries += len(result)
		}
		return result, err
	}
	operation()
	t.Logf("ReadDir returned %d vault entries", entries)
	return entries
}

func measureRewriteEnumeration(t *testing.T, operation string, size int) int {
	t.Helper()
	const original = "[[Anchor]]\n[[/group/Anchor]]\n[[/group/missing/Anchor]]\n"
	files := map[string]string{"group/Anchor.md": "Anchor\n"}
	for i := range size {
		files[fmt.Sprintf("group/Note%03d.md", i)] = original
	}
	build := Build
	if operation == "add" {
		build = buildStrict
	}
	vault := moveVaultWithBuild(t, files, build)
	if operation == "add" {
		writeVaultFile(t, vault, "extra/Anchor.md", "New anchor\n")
	}
	var rewritten []RewrittenLink
	entries := countVaultDirectoryEntries(t, vault, func() {
		switch operation {
		case "add":
			result, err := runMutationWithoutOracle(t, "This test counts only the mutation directory reads; the comparison scan would change the measured count.", func() (*AddResult, error) {
				return Add(vault, AddOptions{Files: []string{"extra/Anchor.md"}, AutoDisambiguate: true})
			})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.Added, []string{"extra/Anchor.md"}) {
				t.Fatalf("added %v", result.Added)
			}
			rewritten = result.Rewritten
		case "convert":
			result, err := Convert(vault, ConvertOptions{ToFormat: "markdown"})
			if err != nil {
				t.Fatal(err)
			}
			rewritten = result.Rewritten
		case "repair":
			result, err := Repair(vault, RepairOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rewritten = result.Rewritten
		case "simplify":
			result, err := Simplify(vault, SimplifyOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rewritten = result.Rewritten
		case "disambiguate-scan":
			result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "Anchor", Target: "group/Anchor.md"})
			if err != nil {
				t.Fatal(err)
			}
			rewritten = result.Rewritten
		default:
			t.Fatalf("unexpected operation %q", operation)
		}
	})
	wantRewrites := size
	if operation == "convert" {
		wantRewrites *= 3
	}
	if len(rewritten) != wantRewrites {
		t.Fatalf("rewrote %d links, want %d", len(rewritten), wantRewrites)
	}
	for name, before := range files {
		after := readVaultFile(t, vault, name)
		if name != "group/Anchor.md" && after == before {
			t.Errorf("%s still contains its original links", name)
		}
	}
	if operation == "add" {
		files["extra/Anchor.md"] = "New anchor\n"
		assertMutationNotePaths(t, vault, files)
	}
	return entries
}

func measureMoveEnumeration(t *testing.T, operation string, size int) int {
	t.Helper()
	const incoming = "[[group/Anchor]]\n[See][ref]\n\n[ref]: ../group/Anchor.md (title)\n"
	files := map[string]string{"group/Anchor.md": "Anchor\n"}
	for i := range size {
		files[fmt.Sprintf("group/Note%03d.md", i)] = "Group note\n"
		files[fmt.Sprintf("references/Ref%03d.md", i)] = incoming
	}
	vault := newMoveVault(t, files)
	if operation == "move-directory" {
		writeVaultFile(t, vault, "group/data.bin", "Disk-only asset")
	}
	opts := MoveTemplateOptions{From: "group", Template: "moved/{basename}", Directory: true}
	var rewritten []RewrittenLink
	entries := countVaultDirectoryEntries(t, vault, func() {
		switch operation {
		case "move":
			result, err := runMutationWithoutOracle(t, "This test counts only the mutation directory reads; the comparison scan would change the measured count.", func() (*MoveResult, error) {
				return Move(vault, MoveOptions{From: "group/Anchor.md", To: "moved/Anchor.md"})
			})
			if err != nil {
				t.Fatal(err)
			}
			rewritten = result.Rewritten
		case "move-directory":
			result, err := runMutationWithoutOracle(t, "This test counts only the mutation directory reads; the comparison scan would change the measured count.", func() (*MoveDirResult, error) {
				return MoveDir(vault, MoveDirOptions{FromDir: "group", ToDir: "moved"})
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Moved) != size+2 {
				t.Fatalf("moved %d files, want %d", len(result.Moved), size+2)
			}
			rewritten = result.Rewritten
		case "move-template-plan":
			result, err := PlanMoveTemplate(vault, opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Moved) != size+1 {
				t.Fatalf("planned %d moves, want %d", len(result.Moved), size+1)
			}
		case "move-template":
			result, err := runMutationWithoutOracle(t, "This test counts only the mutation directory reads; the comparison scan would change the measured count.", func() (*MoveDirResult, error) { return MoveTemplate(vault, opts) })
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Moved) != size+1 {
				t.Fatalf("moved %d files, want %d", len(result.Moved), size+1)
			}
			rewritten = result.Rewritten
		default:
			t.Fatalf("unexpected operation %q", operation)
		}
	})
	if operation != "move-template-plan" && len(rewritten) != 2*size {
		t.Fatalf("rewrote %d links, want %d", len(rewritten), 2*size)
	}
	expected := make(map[string]string, len(files))
	for source, content := range files {
		dest := source
		if operation != "move-template-plan" {
			if source == "group/Anchor.md" || operation != "move" && strings.HasPrefix(source, "group/") {
				dest = "moved/" + filepath.Base(source)
				if _, err := os.Lstat(filepath.Join(vault, source)); !os.IsNotExist(err) {
					t.Errorf("source %s still exists or cannot be checked: %v", source, err)
				}
			}
			if content == incoming {
				content = "[[moved/Anchor]]\n[See][ref]\n\n[ref]: /moved/Anchor.md (title)\n"
			}
		}
		if got := readVaultFile(t, vault, dest); got != content {
			t.Errorf("%s = %q, want %q", dest, got, content)
		}
		expected[dest] = content
	}
	assertMutationNotePaths(t, vault, expected)
	if operation == "move-directory" {
		if got := readVaultFile(t, vault, "moved/data.bin"); got != "Disk-only asset" {
			t.Errorf("moved asset = %q", got)
		}
	}
	return entries
}

func assertMutationNotePaths(t *testing.T, vault string, expected map[string]string) {
	t.Helper()
	nodes := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
	if len(nodes) != len(expected) {
		t.Fatalf("indexed %d notes, want %d", len(nodes), len(expected))
	}
	for _, node := range nodes {
		if _, ok := expected[node.path]; !ok {
			t.Errorf("unexpected indexed note %s", node.path)
		}
	}
}

type countedEntryInfo struct {
	os.DirEntry
	infoCalls *int
}

func (entry countedEntryInfo) Info() (os.FileInfo, error) {
	(*entry.infoCalls)++
	return entry.DirEntry.Info()
}

func TestRepairDistinctCaseAliasesReadEachEntryInfoOnce(t *testing.T) {
	for _, size := range []int{4, 16} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			files := map[string]string{"group/Anchor.md": "Anchor\n"}
			for i := range size {
				files[fmt.Sprintf("group/Data%02d.txt", i)] = "Asset\n"
				files[fmt.Sprintf("group/Note%02d.md", i)] = fmt.Sprintf("[existing](/group/data%02d.txt)\n[[/group/missing/Anchor]]\n", i)
			}
			vault := newMoveVault(t, files)
			parent := disk.Join(disk.FromOS(vault), "group")
			if _, err := disk.Lstat(disk.Join(parent, "data00.txt")); os.IsNotExist(err) {
				t.Skip("filesystem distinguishes the case alias")
			} else if err != nil {
				t.Fatal(err)
			}

			infoCalls := 0
			readDir := disk.ReadDir
			t.Cleanup(func() { disk.ReadDir = readDir })
			disk.ReadDir = func(path disk.Path) ([]os.DirEntry, error) {
				entries, err := readDir(path)
				if path == parent {
					for i, entry := range entries {
						entries[i] = countedEntryInfo{entry, &infoCalls}
					}
				}
				return entries, err
			}
			result, err := Repair(vault, RepairOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Rewritten) != size {
				t.Fatalf("rewrote %d links, want %d", len(result.Rewritten), size)
			}
			for i := range size {
				name := fmt.Sprintf("group/Note%02d.md", i)
				want := fmt.Sprintf("[existing](/group/data%02d.txt)\n[[Anchor]]\n", i)
				if got := readVaultFile(t, vault, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			t.Logf("DirEntry.Info called %d times for %d sibling entries", infoCalls, len(files))
			if infoCalls > len(files) {
				t.Errorf("DirEntry.Info called %d times, want at most %d", infoCalls, len(files))
			}
		})
	}
}
