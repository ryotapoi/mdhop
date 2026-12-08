package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUpdateContentChange(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Verify A→B edge exists.
	edges := queryEdges(t, dbPath(vault), "A.md")
	var hasB bool
	for _, e := range edges {
		if e.targetName == "B" && e.linkType == LinkTypeWikilink {
			hasB = true
		}
	}
	if !hasB {
		t.Fatal("expected A→B edge before update")
	}

	// Change A.md to link to C instead of B.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[C]]\n#tagA\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"A.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Updated) != 1 || result.Updated[0] != "A.md" {
		t.Errorf("Updated = %v, want [A.md]", result.Updated)
	}

	// A→B edge should be gone, A→C should exist.
	edges = queryEdges(t, dbPath(vault), "A.md")
	var hasBAfter, hasCAfter bool
	for _, e := range edges {
		if e.targetName == "B" && e.linkType == LinkTypeWikilink {
			hasBAfter = true
		}
		if e.targetName == "C" && e.linkType == LinkTypeWikilink {
			hasCAfter = true
		}
	}
	if hasBAfter {
		t.Error("A→B edge should have been removed")
	}
	if !hasCAfter {
		t.Error("A→C edge should have been created")
	}
}

func TestUpdateResolvesNFCInputToNFDPath(t *testing.T) {
	vault := t.TempDir()
	nfdPath := "Cafe\u0301.md"
	nfcPath := "Caf\u00e9.md"
	if err := os.WriteFile(filepath.Join(vault, nfdPath), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatalf("write NFD note: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatalf("write A: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, nfdPath), []byte("[[A]]\n#tag\n"), 0o644); err != nil {
		t.Fatalf("rewrite NFD note: %v", err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{nfcPath}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Updated) != 1 || result.Updated[0] != nfcPath {
		t.Fatalf("Updated = %+v, want [%s]", result.Updated, nfcPath)
	}
}

func TestUpdateDeletedFileWithRefs(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Remove B.md from disk (A references B).
	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Phantomed) != 1 || result.Phantomed[0] != "B.md" {
		t.Errorf("Phantomed = %v, want [B.md]", result.Phantomed)
	}

	// B should now be a phantom.
	phantoms := queryNodes(t, dbPath(vault), "phantom")
	var foundB bool
	for _, p := range phantoms {
		if p.name == "B" {
			foundB = true
			if p.existsFlag != 0 {
				t.Errorf("phantom B should have exists_flag=0")
			}
		}
	}
	if !foundB {
		t.Error("phantom B not found after update")
	}
}

func TestUpdateDeletedFileNoRefs(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Remove C.md from disk (no references to C).
	if err := os.Remove(filepath.Join(vault, "C.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"C.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "C.md" {
		t.Errorf("Deleted = %v, want [C.md]", result.Deleted)
	}

	// C node should not exist at all.
	notes := queryNodes(t, dbPath(vault), "note")
	for _, n := range notes {
		if n.path == "C.md" {
			t.Error("C.md note should have been deleted")
		}
	}
	phantoms := queryNodes(t, dbPath(vault), "phantom")
	for _, p := range phantoms {
		if p.name == "C" {
			t.Error("phantom C should not exist (no references)")
		}
	}
}

func TestUpdateDanglingNoteSymlinks(t *testing.T) {
	for _, mode := range []WikilinkMode{WikilinkStrict, WikilinkNearest, WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			target := filepath.Join(t.TempDir(), "target.md")
			if err := os.WriteFile(target, []byte("# Target\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			names := []string{"Referenced.md", "Unreferenced.md"}
			for _, name := range names {
				if err := os.Symlink(target, filepath.Join(vault, name)); err != nil {
					t.Fatal(err)
				}
			}
			writeVaultFile(t, vault, "Source.md", "[link](Referenced.md)\n")
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatalf("build: %v", err)
			}
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}

			result, err := Update(vault, UpdateOptions{Files: names})
			if err != nil {
				t.Fatalf("update: %v", err)
			}
			if len(result.Updated) != 0 || !slices.Equal(result.Deleted, []string{"Unreferenced.md"}) || !slices.Equal(result.Phantomed, []string{"Referenced.md"}) {
				t.Errorf("update = %+v, want Unreferenced.md deleted and Referenced.md phantomed", result)
			}
			notes := queryNodes(t, dbPath(vault), NodeTypeNote)
			if len(notes) != 1 || notes[0].path != "Source.md" {
				t.Errorf("notes = %+v, want only Source.md", notes)
			}
			edges := queryEdges(t, dbPath(vault), "Source.md")
			if len(edges) != 1 || edges[0].targetType != NodeTypePhantom || edges[0].targetName != "Referenced" {
				t.Errorf("Source.md edges = %+v, want one link to the Referenced phantom", edges)
			}
			for _, name := range names {
				got, err := os.Readlink(filepath.Join(vault, name))
				if err != nil || got != target {
					t.Errorf("readlink %s = %q, %v, want %q", name, got, err, target)
				}
			}
		})
	}
}

func TestUpdateAmbiguousLinkRootPriority(t *testing.T) {
	// D.md at root + sub/D.md → [[D]] resolves to root D.md via root priority → success.
	vault := copyVault(t, "vault_update")
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "D.md"), []byte("# D sub\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "D.md"), []byte("# D root\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Update A.md to link to [[D]] — root priority resolves to D.md at root.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n[[D]]\n#tagA\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, err := Update(vault, UpdateOptions{Files: []string{"A.md"}})
	if err != nil {
		t.Fatalf("expected success (root priority), got: %v", err)
	}

	// Verify the edge points to root D.md.
	edges := queryEdges(t, dbPath(vault), "A.md")
	var hasDNote bool
	for _, e := range edges {
		if e.targetName == "D" && e.targetType == NodeTypeNote {
			hasDNote = true
		}
	}
	if !hasDNote {
		t.Error("A→D edge should exist and point to note")
	}
}

func TestUpdateAmbiguousLinkNoRoot(t *testing.T) {
	// sub1/D.md + sub2/D.md (no root) → [[D]] is ambiguous → error.
	vault := copyVault(t, "vault_update")
	if err := os.MkdirAll(filepath.Join(vault, "sub1"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "sub2"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub1", "D.md"), []byte("# D1\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub2", "D.md"), []byte("# D2\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	beforeEdges := countEdges(t, dbPath(vault))

	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n[[D]]\n#tagA\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, err := Update(vault, UpdateOptions{Files: []string{"A.md"}})
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("expected ambiguous link error, got: %v", err)
	}
	if err != nil && !strings.Contains(err.Error(), "(candidates: sub1/D.md, sub2/D.md)") {
		t.Errorf("expected candidates in error, got: %v", err)
	}

	afterEdges := countEdges(t, dbPath(vault))
	if beforeEdges != afterEdges {
		t.Errorf("edges changed: %d → %d", beforeEdges, afterEdges)
	}
}

func TestUpdateOrphanCleanup(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// #tagA should exist (only A references it).
	tags := queryNodes(t, dbPath(vault), "tag")
	var hasTagA bool
	for _, tag := range tags {
		if tag.name == "#tagA" {
			hasTagA = true
		}
	}
	if !hasTagA {
		t.Fatal("#tagA should exist before update")
	}

	// Update A.md to remove #tagA.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := Update(vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("update: %v", err)
	}

	// #tagA should be cleaned up.
	tags = queryNodes(t, dbPath(vault), "tag")
	for _, tag := range tags {
		if tag.name == "#tagA" {
			t.Error("#tagA should have been cleaned up as orphan")
		}
	}
	// #shared should still exist.
	var hasShared bool
	for _, tag := range tags {
		if tag.name == "#shared" {
			hasShared = true
		}
	}
	if !hasShared {
		t.Error("#shared tag should still exist")
	}
}

func TestUpdateMtime(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Rewrite A.md (changes mtime).
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n#tagA\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := Update(vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("update: %v", err)
	}

	// Verify mtime matches disk.
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var dbMtime int64
	if err := db.QueryRow("SELECT mtime FROM nodes WHERE path='A.md'").Scan(&dbMtime); err != nil {
		t.Fatalf("query mtime: %v", err)
	}
	info, err := os.Stat(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if dbMtime != info.ModTime().Unix() {
		t.Errorf("mtime = %d, want %d", dbMtime, info.ModTime().Unix())
	}
}

func TestUpdateMultipleFiles(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Rewrite both A and B.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[C]]\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write A: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[C]]\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write B: %v", err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"A.md", "B.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Updated) != 2 {
		t.Errorf("Updated = %v, want 2 files", result.Updated)
	}

	// Both should now link to C.
	edgesA := queryEdges(t, dbPath(vault), "A.md")
	edgesB := queryEdges(t, dbPath(vault), "B.md")
	var aToC, bToC bool
	for _, e := range edgesA {
		if e.targetName == "C" && e.linkType == LinkTypeWikilink {
			aToC = true
		}
	}
	for _, e := range edgesB {
		if e.targetName == "C" && e.linkType == LinkTypeWikilink {
			bToC = true
		}
	}
	if !aToC {
		t.Error("A→C edge not found")
	}
	if !bToC {
		t.Error("B→C edge not found")
	}
}

func TestUpdateNoIndex(t *testing.T) {
	vault := copyVault(t, "vault_update")
	_, err := Update(vault, UpdateOptions{Files: []string{"A.md"}})
	if err == nil || !strings.Contains(err.Error(), "index not found") {
		t.Errorf("expected index not found error, got: %v", err)
	}
}

func TestUpdateDeletedWithSimultaneousRef(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Remove B.md and simultaneously update A.md (A references B).
	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	// A still links to B.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"A.md", "B.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Updated) != 1 || result.Updated[0] != "A.md" {
		t.Errorf("Updated = %v, want [A.md]", result.Updated)
	}
	// Phase A creates A→phantom(B) edge via resolveLink (B is removed from maps).
	// Phase B finds note B has 0 incoming edges (the new edge points to phantom B,
	// not note B), so note B is completely deleted rather than phantom-converted.
	if len(result.Deleted) != 1 || result.Deleted[0] != "B.md" {
		t.Errorf("Deleted = %v, want [B.md]", result.Deleted)
	}

	// A→B edge should point to phantom B (created by resolveLink in Phase A).
	edges := queryEdges(t, dbPath(vault), "A.md")
	var hasPhantomB bool
	for _, e := range edges {
		if e.targetName == "B" && e.targetType == NodeTypePhantom {
			hasPhantomB = true
		}
	}
	if !hasPhantomB {
		t.Error("A should link to phantom B after simultaneous update+delete")
	}
}

func TestUpdatePartialErrorNoChanges(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	beforeNotes := countNotes(t, dbPath(vault))
	beforeEdges := countEdges(t, dbPath(vault))

	_, err := Update(vault, UpdateOptions{Files: []string{"A.md", "NotExist.md"}})
	if err == nil || !strings.Contains(err.Error(), "file not registered") {
		t.Errorf("expected file not registered error, got: %v", err)
	}

	afterNotes := countNotes(t, dbPath(vault))
	afterEdges := countEdges(t, dbPath(vault))
	if beforeNotes != afterNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, afterNotes)
	}
	if beforeEdges != afterEdges {
		t.Errorf("edges changed: %d → %d", beforeEdges, afterEdges)
	}
}

func TestUpdateBasenameCountTransition(t *testing.T) {
	// Two files with same basename → delete one → basename becomes unique.
	vault := copyVault(t, "vault_update")
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Create sub/A.md (same basename as A.md).
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("# A sub\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// B.md links to A using path link (not basename → not ambiguous).
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[sub/A]]\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Remove sub/A.md from disk.
	if err := os.Remove(filepath.Join(vault, "sub", "A.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Update sub/A.md — after this, basename "a" is unique.
	// B links to sub/A, so sub/A.md has incoming edges → phantom conversion.
	result, err := Update(vault, UpdateOptions{Files: []string{"sub/A.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Phantomed) != 1 || result.Phantomed[0] != "sub/A.md" {
		t.Errorf("Phantomed = %v, want [sub/A.md]", result.Phantomed)
	}

	// Now update B.md with [[A]] — should resolve to A.md (now unique basename).
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[A]]\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write B: %v", err)
	}
	result2, err := Update(vault, UpdateOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("update B: %v", err)
	}
	if len(result2.Updated) != 1 {
		t.Errorf("Updated = %v, want [B.md]", result2.Updated)
	}

	// B→A should resolve to note (not phantom).
	edges := queryEdges(t, dbPath(vault), "B.md")
	var hasNoteA bool
	for _, e := range edges {
		if e.targetName == "A" && e.targetType == NodeTypeNote {
			hasNoteA = true
		}
	}
	if !hasNoteA {
		t.Error("B→A should resolve to note A.md after basename collision resolved")
	}
}

func TestUpdateIncomingEdgesPreserved(t *testing.T) {
	vault := copyVault(t, "vault_update")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// B→A edge should exist.
	edgesB := queryEdges(t, dbPath(vault), "B.md")
	var hasBtoA bool
	for _, e := range edgesB {
		if e.targetName == "A" {
			hasBtoA = true
		}
	}
	if !hasBtoA {
		t.Fatal("B→A edge should exist before update")
	}

	// Update A.md (non-target file B's edges should be preserved).
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n#tagA\n#shared\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Update(vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("update: %v", err)
	}

	// B→A edge should still exist.
	edgesB = queryEdges(t, dbPath(vault), "B.md")
	var hasBtoAAfter bool
	for _, e := range edgesB {
		if e.targetName == "A" {
			hasBtoAAfter = true
		}
	}
	if !hasBtoAAfter {
		t.Error("B→A incoming edge should be preserved after updating A")
	}
}

// --- Meta update tests ---

func TestUpdateMetaRemoveFrontmatter(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: Hello\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if c := countMeta(t, dbPath(vault)); c != 1 {
		t.Fatalf("expected 1 meta row before update, got %d", c)
	}

	// Remove frontmatter.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("content only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("update: %v", err)
	}

	if c := countMeta(t, dbPath(vault)); c != 0 {
		t.Errorf("expected 0 meta rows after removing frontmatter, got %d", c)
	}
}

func TestUpdateMetaWarnings(t *testing.T) {
	vault := t.TempDir()
	// Create mdhop.toml with date type for "date" key.
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"),
		[]byte("[meta]\n[meta.types]\ndate = 'date'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ndate: 2024-01-01\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Update with invalid date value.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ndate: not-a-date\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := Update(vault, UpdateOptions{Files: []string{"A.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(result.Warnings) != 1 {
		t.Errorf("expected 1 warning, got %d: %v", len(result.Warnings), result.Warnings)
	}
}

func TestUpdateMetaRoundTrip(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: V1\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, dbPath(vault), "A.md")
	if len(meta) != 1 || meta[0].Value != "V1" {
		t.Fatalf("step 1: expected title=V1, got %+v", meta)
	}

	// Update #1: change to V2.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: V2\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("update 1: %v", err)
	}
	meta = queryMetaForPath(t, dbPath(vault), "A.md")
	if len(meta) != 1 || meta[0].Value != "V2" {
		t.Errorf("step 2: expected title=V2, got %+v", meta)
	}

	// Update #2: change to V3 and add a key.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: V3\nauthor: Alice\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("update 2: %v", err)
	}
	meta = queryMetaForPath(t, dbPath(vault), "A.md")
	if len(meta) != 2 {
		t.Errorf("step 3: expected 2 meta rows, got %d: %+v", len(meta), meta)
	}
}

func TestUpdateInvalidConfig(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	beforeMeta := countMeta(t, dbPath(vault))

	// Write invalid config.
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta]\n[meta.types]\ndate = 'invalid_type'\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Update(vault, UpdateOptions{Files: []string{"A.md"}})
	if err == nil {
		t.Fatal("expected error for invalid config")
	}
	if !strings.Contains(err.Error(), "unknown type") {
		t.Errorf("unexpected error: %v", err)
	}

	afterMeta := countMeta(t, dbPath(vault))
	if beforeMeta != afterMeta {
		t.Errorf("meta count changed: %d → %d", beforeMeta, afterMeta)
	}
}

func TestUpdateRootDeletedResolvesToSubdir(t *testing.T) {
	// A.md(root) + sub/A.md. B.md has [[A]].
	// Delete A.md from disk, then update A.md + B.md.
	// After update, basename "a" count = 1 (sub/A.md only).
	// B.md's [[A]] resolves to sub/A.md (unique basename) → no ambiguity.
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
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Delete root A.md from disk.
	if err := os.Remove(filepath.Join(vault, "A.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	// Update B.md content to trigger re-parse.
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"A.md", "B.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	if len(result.Deleted) != 1 || result.Deleted[0] != "A.md" {
		t.Errorf("Deleted = %v, want [A.md]", result.Deleted)
	}
	if len(result.Phantomed) != 0 {
		t.Errorf("Phantomed = %v, want []", result.Phantomed)
	}

	var rootNoteExists bool
	for _, n := range queryNodes(t, dbPath(vault), NodeTypeNote) {
		if n.path == "A.md" {
			rootNoteExists = true
		}
	}
	if rootNoteExists {
		t.Error("root note at A.md should be removed")
	}

	var phantomAExists bool
	for _, n := range queryNodes(t, dbPath(vault), NodeTypePhantom) {
		if n.name == "A" {
			phantomAExists = true
		}
	}
	if phantomAExists {
		t.Error("phantom node A should not remain")
	}

	// B.md's [[A]] should now point to sub/A.md (the only remaining A).
	edges := queryEdges(t, dbPath(vault), "B.md")
	notes := queryNodes(t, dbPath(vault), NodeTypeNote)
	var targetPaths []string
	for _, e := range edges {
		if e.targetName == "A" && e.targetType == NodeTypeNote {
			for _, n := range notes {
				if n.nodeKey == e.targetKey {
					targetPaths = append(targetPaths, n.path)
				}
			}
		}
	}
	if len(targetPaths) != 1 || targetPaths[0] != "sub/A.md" {
		t.Errorf("B→A edge target paths = %v, want [sub/A.md]", targetPaths)
	}
}

func TestUpdateRegisteredAsset(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "image.png", "original")
	writeVaultFile(t, vault, "A.md", "![[image.png]]\n")
	buildForQuery(t, vault)

	writeVaultFile(t, vault, "image.png", "[[A]] #tag\n")
	status, err := Status(vault)
	if err != nil || !slices.Equal(status.Modified, []string{"image.png"}) {
		t.Fatalf("status before update = %+v, %v, want image.png modified", status, err)
	}

	result, err := Update(vault, UpdateOptions{Files: []string{"image.png", "./image.png"}})
	if err != nil || !slices.Equal(result.Updated, []string{"image.png"}) {
		t.Fatalf("update = %+v, %v, want image.png updated once", result, err)
	}
	status, err = Status(vault)
	if err != nil || len(status.Modified) != 0 {
		t.Fatalf("status after update = %+v, %v, want no modified files", status, err)
	}
	links, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{"outgoing"}})
	if err != nil || len(links.Outgoing) != 1 || links.Outgoing[0].Type != NodeTypeAsset || links.Outgoing[0].Path != "image.png" {
		t.Fatalf("A.md outgoing = %+v, %v, want image.png asset", links, err)
	}
	if edges := queryEdges(t, dbPath(vault), "image.png"); len(edges) != 0 {
		t.Fatalf("image.png edges = %+v, want none", edges)
	}
}

func TestUpdateMissingAssetWithNote(t *testing.T) {
	for _, test := range []struct {
		name    string
		replace func(string) error
	}{
		{"removed", func(string) error { return nil }},
		{"directory replacement", func(path string) error { return os.Mkdir(path, 0o755) }},
		{"dangling symlink", func(path string) error { return os.Symlink("missing.png", path) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			testUpdateMissingAssetWithNote(t, test.replace)
		})
	}
}

func testUpdateMissingAssetWithNote(t *testing.T, replace func(string) error) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "image.png", "root")
	writeVaultFile(t, vault, "sub/image.png", "sub")
	writeVaultFile(t, vault, "A.md", "![[image.png]]\n")
	writeVaultFile(t, vault, "B.md", "![[image.png]]\n")
	buildStrictVault(t, vault)

	asset := filepath.Join(vault, "image.png")
	if err := os.Remove(asset); err != nil {
		t.Fatal(err)
	}
	if err := replace(asset); err != nil {
		t.Fatal(err)
	}
	status, err := Status(vault)
	if err != nil || !slices.Equal(status.Deleted, []string{"image.png"}) {
		t.Fatalf("status before update = %+v, %v, want image.png deleted", status, err)
	}
	result, err := Update(vault, UpdateOptions{Files: []string{"image.png", "B.md"}})
	if err != nil || !slices.Equal(result.Updated, []string{"B.md"}) || !slices.Equal(result.Phantomed, []string{"image.png"}) {
		t.Fatalf("update = %+v, %v, want B.md updated and image.png phantomed", result, err)
	}
	status, err = Status(vault)
	if err != nil || len(status.Deleted) != 0 {
		t.Fatalf("status after update = %+v, %v, want no deleted files", status, err)
	}
	for _, expected := range []struct {
		source, path, name string
		targetType         NodeType
	}{
		{"A.md", "", "image.png", NodeTypePhantom},
		{"B.md", "sub/image.png", "image.png", NodeTypeAsset},
	} {
		links, err := Query(vault, EntrySpec{File: expected.source}, QueryOptions{Relations: []string{"outgoing"}})
		if err != nil || len(links.Outgoing) != 1 {
			t.Fatalf("%s outgoing = %+v, %v, want one target", expected.source, links, err)
		}
		target := links.Outgoing[0]
		if target.Type != expected.targetType || target.Path != expected.path || target.Name != expected.name {
			t.Errorf("%s target = %+v, want %+v", expected.source, target, expected)
		}
	}
}

func TestUpdateAssetSymlinkToDirectory(t *testing.T) {
	vault := t.TempDir()
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(vault, "directory.png")); err != nil {
		t.Fatal(err)
	}
	buildForQuery(t, vault)

	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(target, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	status, err := Status(vault)
	if err != nil || !slices.Equal(status.Modified, []string{"directory.png"}) {
		t.Fatalf("status before update = %+v, %v, want directory.png modified", status, err)
	}
	result, err := Update(vault, UpdateOptions{Files: []string{"directory.png"}})
	if err != nil || !slices.Equal(result.Updated, []string{"directory.png"}) {
		t.Fatalf("update = %+v, %v, want directory.png updated", result, err)
	}
	status, err = Status(vault)
	if err != nil || len(status.Modified) != 0 || len(status.Deleted) != 0 {
		t.Fatalf("status after update = %+v, %v, want no modified or deleted files", status, err)
	}
}
